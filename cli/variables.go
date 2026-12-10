package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/enbu-net/enbu/app"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

// Variable names in the output, never their values.
const (
	keyFile = "file"
	keyKeys = "keys"
	keyHere = "local"
)

// Values of the action key of set and unset.
const (
	actionSet   = "set"
	actionUnset = "unset"
)

func newSetCommand(a *app.App, dir string) *cobra.Command {
	var envName string
	cmd := &cobra.Command{
		Use:   "set PATH KEY[=VALUE]...",
		Short: "Set variables in a key-value file of the environment",
		Long: `Sets each KEY in the key-value file PATH (any file of KEY=VALUE lines),
creating the file in the environment if it is not there yet. Comments and the
order of the other lines stay.

A KEY given without =VALUE is asked for without showing what you type, or read
as one line from standard input when it is not a terminal, so the value stays
out of your shell history.

The copy of PATH in this folder follows while it holds what enbu last wrote.`,
		Example: `  enbu set .env API_URL=https://api.example.com
  enbu set config/app.env API_KEY        # asks for the value`,
		Args: appArgs(cobra.MinimumNArgs(2)),
		RunE: func(cmd *cobra.Command, args []string) error {
			paths, err := folderPaths(a, dir, args[:1])
			if err != nil {
				return err
			}
			set, err := readAssignments(cmd, args[1:])
			if err != nil {
				return err
			}
			result, err := a.SetVariables(cmd.Context(), app.Env(envName), paths[0], set, nil)
			if err != nil {
				return err
			}
			return reportVariables(cmd, a, envName, actionSet, result, sortedKeys(set))
		},
	}
	cmd.Flags().StringVarP(&envName, flagEnv, "e", "", usageEnv)
	return cmd
}

func newUnsetCommand(a *app.App, dir string) *cobra.Command {
	var envName string
	cmd := &cobra.Command{
		Use:   "unset PATH KEY...",
		Short: "Remove variables from a key-value file of the environment",
		Long: `Removes each KEY from the key-value file PATH. A file left with no line
leaves the environment. The copy of PATH in this folder follows while it holds
what enbu last wrote.`,
		Args: appArgs(cobra.MinimumNArgs(2)),
		RunE: func(cmd *cobra.Command, args []string) error {
			paths, err := folderPaths(a, dir, args[:1])
			if err != nil {
				return err
			}
			result, err := a.SetVariables(cmd.Context(), app.Env(envName), paths[0], nil, args[1:])
			if err != nil {
				return err
			}
			return reportVariables(cmd, a, envName, actionUnset, result, args[1:])
		},
	}
	cmd.Flags().StringVarP(&envName, flagEnv, "e", "", usageEnv)
	return cmd
}

// readAssignments reads KEY=VALUE arguments, asking for the value of each
// bare KEY.
func readAssignments(cmd *cobra.Command, args []string) (map[string]string, error) {
	set := map[string]string{}
	var lines *bufio.Reader
	for _, arg := range args {
		key, value, ok := strings.Cut(arg, "=")
		if !ok {
			if lines == nil {
				lines = bufio.NewReader(cmd.InOrStdin())
			}
			var err error
			if value, err = readValue(cmd, lines, key); err != nil {
				return nil, err
			}
		}
		if _, dup := set[key]; dup {
			return nil, invalidArgument("a variable is named twice", nil)
		}
		set[key] = value
	}
	return set, nil
}

// readValue asks for key's value without echoing it on a terminal, or reads
// one line from standard input.
func readValue(cmd *cobra.Command, lines *bufio.Reader, key string) (string, error) {
	if f, ok := cmd.InOrStdin().(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Value for %s: ", key)
		b, err := term.ReadPassword(int(f.Fd()))
		_, _ = fmt.Fprintln(cmd.ErrOrStderr())
		if err != nil {
			// An interrupted prompt or a closed terminal gave no value.
			return "", invalidArgument("no value given for a variable", nil)
		}
		return string(b), nil
	}
	line, err := lines.ReadString('\n')
	if err != nil && (!errors.Is(err, io.EOF) || line == "") {
		return "", invalidArgument("no value given on standard input for a variable", nil)
	}
	return strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r"), nil
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func reportVariables(cmd *cobra.Command, a *app.App, envName, action string, result *app.VariablesResult, keys []string) error {
	if jsonEnabled(cmd) {
		return writeJSON(cmd, map[string]any{
			keyAction:      action,
			keyEnvironment: resolvedEnvironmentName(cmd, a, envName),
			keyFile:        result.Path,
			keyKeys:        keys,
			keyHere:        result.Local,
			"missing":      result.Missing,
		})
	}
	changed := keys
	if action == actionUnset {
		changed = without(keys, result.Missing)
		if len(result.Missing) > 0 {
			cmd.Printf("%s %s not in %s\n", strings.Join(result.Missing, ", "), isOrAre(len(result.Missing)), result.Path)
		}
		if len(changed) == 0 {
			printWarnings(cmd, result.Warnings)
			return nil
		}
		cmd.Printf("✓ Removed %s from %s\n", strings.Join(changed, ", "), result.Path)
	} else {
		cmd.Printf("✓ Set %s in %s\n", strings.Join(changed, ", "), result.Path)
	}
	switch {
	case result.Dropped && result.Absent:
		cmd.Printf("  That was its last variable, so the environment no longer has this file.\n")
	case result.Local:
		cmd.Printf("  The copy here was updated too.\n")
	case result.Absent:
		cmd.Printf("  There is no copy here: run 'enbu pull' to save it.\n")
	default:
		cmd.Printf("  The copy here was changed here, so it was left as it is: send it with 'enbu push', or take the environment's with 'enbu pull --replace'.\n")
	}
	printWarnings(cmd, result.Warnings)
	return nil
}

func printWarnings(cmd *cobra.Command, warnings []app.Warning) {
	for _, w := range app.WarningMessages(warnings) {
		cmd.Printf("  %s\n", w)
	}
}

// without is keys less the ones in drop, in order.
func without(keys, drop []string) []string {
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		if !slices.Contains(drop, k) {
			out = append(out, k)
		}
	}
	return out
}

func isOrAre(n int) string {
	if n == 1 {
		return "is"
	}
	return "are"
}
