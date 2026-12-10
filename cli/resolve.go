package cli

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/environment"
	"github.com/spf13/cobra"
)

func newResolveCommand(a *app.App) *cobra.Command {
	var (
		envName string
		seen    string
		picks   []string
		deletes []string
	)
	cmd := &cobra.Command{
		Use:   "resolve [KEY=VALUE...]",
		Short: "Choose between secrets that were changed at the same time",
		Long: `When two people change the same secret at the same time, nothing is lost and
nothing is chosen for them: reading and writing stop until someone decides.

Without options, resolve lists the conflicts and the candidates for each key.
To settle them, give a decision for every conflicted key:

  enbu resolve --seen ID KEY=VALUE      use this value
  enbu resolve --seen ID --pick KEY=N   use the Nth candidate of the list
  enbu resolve --seen ID --delete KEY   remove the key

ID is printed by the listing. If anyone has written since, the ID no longer
matches and nothing is changed, so a value you have not seen is never replaced.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			set, err := a.ListConflicts(cmd.Context(), envName)
			if err != nil {
				return err
			}
			if len(args)+len(picks)+len(deletes) == 0 {
				return printConflicts(cmd, set)
			}
			if seen != set.ID {
				return apperr.New(apperr.CodeConflict, "the conflicts are not the ones you looked at (or --seen is missing); run 'enbu resolve' to see them again", nil)
			}
			choices, err := parseChoices(set.Conflicts, args, picks, deletes)
			if err != nil {
				return err
			}
			// The heads just listed are the ones the choices were made against.
			if err := a.ResolveConflicts(cmd.Context(), envName, set.Heads, choices); err != nil {
				return err
			}
			if jsonEnabled(cmd) {
				keys := make([]string, len(choices))
				for i, c := range choices {
					keys[i] = c.Key
				}
				return writeJSON(cmd, map[string]any{keyAction: "resolve", keyEnvironment: set.Environment, "keys": keys})
			}
			cmd.Printf("✓ Resolved %d secret(s)\n", len(choices))
			return nil
		},
	}
	cmd.Flags().StringVarP(&envName, flagEnv, "e", "", usageEnv)
	cmd.Flags().StringVar(&seen, "seen", "", "ID of the conflict listing the decisions were made from")
	cmd.Flags().StringArrayVar(&picks, "pick", nil, "Use the Nth candidate of a key, as KEY=N")
	cmd.Flags().StringArrayVar(&deletes, flagDelete, nil, "Delete a conflicted key")
	return cmd
}

func printConflicts(cmd *cobra.Command, set *app.ConflictSet) error {
	conflicts := set.Conflicts
	if jsonEnabled(cmd) {
		return writeJSON(cmd, map[string]any{keyEnvironment: set.Environment, "id": set.ID, "conflicts": conflicts})
	}
	if len(conflicts) == 0 {
		cmd.Println("No conflicts between revisions. For a file push refused, see what each side changed with: enbu diff")
		return nil
	}
	for _, c := range conflicts {
		name := conflictName(c)
		cmd.Printf("%s was changed at the same time:\n", name)
		for i, cand := range c.Candidates {
			switch {
			case cand.Deleted:
				cmd.Printf("  %d) (deleted)\n", i+1)
			case c.Name == "":
				cmd.Printf("  %d) %s\n", i+1, fileCandidate(cand.Value))
			default:
				cmd.Printf("  %d) %s\n", i+1, cand.Value)
			}
		}
	}
	cmd.Printf("Decide every key, for example: enbu resolve --seen %s KEY=VALUE (or --pick KEY=N, --delete KEY; a file takes --pick file:PATH=N, a variable of another file PATH:KEY)\n", set.ID)
	return nil
}

// conflictName is how a conflicted key is shown and named on the command
// line: a file as file:PATH, a variable of the environment's .env by its
// name, and one of another key-value file as PATH:NAME.
func conflictName(c app.KeyConflict) string {
	switch c.Name {
	case "":
		return "file:" + c.Path
	case c.Key:
		return c.Name
	default:
		return c.Path + ":" + c.Name
	}
}

// fileCandidate shows one version of a conflicted file: its text, indented,
// or its size when it is not text.
func fileCandidate(encoded string) string {
	data, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || !utf8.Valid(data) || bytes.ContainsRune(data, 0) {
		return fmt.Sprintf("(%d bytes)", len(data))
	}
	text := strings.TrimSuffix(string(data), "\n")
	return "\n      " + strings.ReplaceAll(text, "\n", "\n      ")
}

func parseChoices(conflicts []app.KeyConflict, values, picks, deletes []string) ([]app.ConflictChoice, error) {
	byKey := map[string]app.KeyConflict{}
	for _, c := range conflicts {
		byKey[c.Key] = c
		byKey[conflictName(c)] = c
	}
	var choices []app.ConflictChoice
	set := func(key string, choice app.ConflictChoice) error {
		c, ok := byKey[key]
		if !ok {
			return apperr.New(apperr.CodeInvalidArgument, "this key has no conflict to resolve", apperr.Params{"key": key})
		}
		choice.Key = c.Key
		choices = append(choices, choice)
		return nil
	}
	for _, kv := range values {
		key, value, ok := strings.Cut(kv, "=")
		if !ok || key == "" {
			return nil, apperr.New(apperr.CodeInvalidArgument, "give each decided value as KEY=VALUE", nil)
		}
		if c, ok := byKey[key]; ok && strings.HasPrefix(c.Key, environment.FilePrefix) {
			return nil, apperr.New(apperr.CodeInvalidArgument, "choose a version of each conflicted key with --pick KEY=N", nil)
		}
		if err := set(key, app.ConflictChoice{Value: value}); err != nil {
			return nil, err
		}
	}
	for _, kn := range picks {
		key, n, ok := strings.Cut(kn, "=")
		idx, err := strconv.Atoi(n)
		c, known := byKey[key]
		if !ok || err != nil || !known || idx < 1 || idx > len(c.Candidates) {
			return nil, apperr.New(apperr.CodeInvalidArgument, "--pick takes KEY=N, where N is a candidate number from the listing of a conflicted key", nil)
		}
		cand := c.Candidates[idx-1]
		if err := set(key, app.ConflictChoice{Value: cand.Value, Delete: cand.Deleted}); err != nil {
			return nil, err
		}
	}
	for _, key := range deletes {
		if err := set(key, app.ConflictChoice{Delete: true}); err != nil {
			return nil, err
		}
	}
	return choices, nil
}
