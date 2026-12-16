package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

type successEnvelope struct {
	OK       bool     `json:"ok"`
	Data     any      `json:"data"`
	Warnings []string `json:"warnings"`
}

// A command that completed only some steps returns their results with the
// failure. Only RenderExecutionError writes the response.
type partialError struct {
	error
	data any
}

func (e *partialError) Unwrap() error { return e.error }

type errorEnvelope struct {
	OK    bool          `json:"ok"`
	Error errorResponse `json:"error"`
	Data  any           `json:"data,omitempty"`
}

type errorResponse struct {
	Code    apperr.Code   `json:"code"`
	Message string        `json:"message"`
	Params  apperr.Params `json:"params"`
}

type helpResponse struct {
	Command     string            `json:"command"`
	Usage       string            `json:"usage"`
	Description string            `json:"description"`
	Commands    []commandResponse `json:"commands"`
	Flags       []flagResponse    `json:"flags"`
}

type commandResponse struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

type flagResponse struct {
	Name      string `json:"name"`
	Shorthand string `json:"shorthand,omitempty"`
	Usage     string `json:"usage"`
	Default   string `json:"default,omitempty"`
}

func jsonEnabled(cmd *cobra.Command) bool {
	flag := cmd.Root().PersistentFlags().Lookup("json")
	return flag != nil && flag.Value.String() == "true"
}

func writeJSON(cmd *cobra.Command, data any, warnings ...string) error {
	if warnings == nil {
		warnings = []string{}
	}
	return encodeJSON(cmd.OutOrStdout(), successEnvelope{
		OK:       true,
		Data:     data,
		Warnings: warnings,
	})
}

func writeErrorJSON(w io.Writer, err error, data any) error {
	payload := apperr.PayloadOf(err)
	return encodeJSON(w, errorEnvelope{
		OK:   false,
		Data: data,
		Error: errorResponse{
			Code:    payload.Code,
			Message: payload.Message,
			Params:  payload.Params,
		},
	})
}

func encodeJSON(w io.Writer, value any) error {
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(false)
	return encoder.Encode(value)
}

func renderHelp(cmd *cobra.Command) error {
	if !jsonEnabled(cmd) {
		return cmd.Help()
	}
	return writeJSON(cmd, commandHelp(cmd))
}

func commandHelp(cmd *cobra.Command) helpResponse {
	commands := make([]commandResponse, 0)
	for _, sub := range cmd.Commands() {
		if !sub.IsAvailableCommand() || sub.IsAdditionalHelpTopicCommand() {
			continue
		}
		commands = append(commands, commandResponse{
			Name:        sub.Name(),
			Description: sub.Short,
		})
	}

	flags := make([]flagResponse, 0)
	seen := make(map[string]bool)
	addFlags := func(set *pflag.FlagSet) {
		set.VisitAll(func(flag *pflag.Flag) {
			if seen[flag.Name] {
				return
			}
			seen[flag.Name] = true
			flags = append(flags, flagResponse{
				Name:      flag.Name,
				Shorthand: flag.Shorthand,
				Usage:     flag.Usage,
				Default:   flag.DefValue,
			})
		})
	}
	addFlags(cmd.NonInheritedFlags())
	addFlags(cmd.InheritedFlags())

	return helpResponse{
		Command:     cmd.CommandPath(),
		Usage:       cmd.UseLine(),
		Description: cmd.Short,
		Commands:    commands,
		Flags:       flags,
	}
}

func humanPrintf(cmd *cobra.Command, format string, args ...any) {
	if !jsonEnabled(cmd) {
		_, _ = fmt.Fprintf(cmd.OutOrStdout(), format, args...)
	}
}

func humanErrorf(cmd *cobra.Command, format string, args ...any) {
	if !jsonEnabled(cmd) {
		_, _ = fmt.Fprintf(cmd.ErrOrStderr(), format, args...)
	}
}

func requestedJSON(cmd *cobra.Command, args []string) bool {
	// Find the target and strip the subcommand names so the remaining
	// positional arguments are the ones passed to its flag parser.
	target, args, _ := cmd.Find(args)
	if target == nil {
		target = cmd
	}
	nonBoolFlags := flagsRequiringValue(target)

	// run disables interspersed flags: everything from the first child
	// argument belongs to the child, even without an explicit "--".
	stopAtPositional := target.Name() == "run"
	skipNext, requested := false, false
	for _, arg := range args {
		if skipNext {
			skipNext = false
			continue
		}
		if arg == "--" || (stopAtPositional && (arg == "-" || !strings.HasPrefix(arg, "-"))) {
			break
		}
		switch {
		case arg == "--json":
			requested = true
		case strings.HasPrefix(arg, "--json="):
			enabled, err := strconv.ParseBool(strings.TrimPrefix(arg, "--json="))
			// A malformed --json value still asks for a machine-readable flag error.
			requested = enabled || err != nil
		case strings.HasPrefix(arg, "--") && !strings.Contains(arg, "="):
			name := strings.TrimPrefix(arg, "--")
			if nonBoolFlags[name] {
				skipNext = true
			}
		case strings.HasPrefix(arg, "-") && len(arg) == 2:
			if nonBoolFlags[arg[1:]] {
				skipNext = true
			}
		}
	}
	return requested
}

// flagsRequiringValue identifies options whose following argument may look
// like --json but is in fact the value of another enbu option.
func flagsRequiringValue(cmd *cobra.Command) map[string]bool {
	flags := make(map[string]bool)
	for _, fs := range []*pflag.FlagSet{cmd.Flags(), cmd.InheritedFlags()} {
		fs.VisitAll(func(f *pflag.Flag) {
			if f.Value.Type() == "bool" {
				return
			}
			flags[f.Name] = true
			if f.Shorthand != "" {
				flags[f.Shorthand] = true
			}
		})
	}
	return flags
}

// RenderExecutionError writes one command execution error using the selected
// output format. JSON errors intentionally go to stdout for process consumers.
// debug (ENBU_DEBUG) also reports the cause.
func RenderExecutionError(cmd *cobra.Command, err error, args []string, debug bool) {
	if _, ok := errors.AsType[*apperr.ExitError](err); ok {
		return // the command enbu ran has already said what it had to say
	}
	err = apperr.Normalize(err)
	if debug {
		apperr.Report(cmd.Context(), cmd.CommandPath(), err)
	}
	var data any
	if partial, ok := errors.AsType[*partialError](err); ok {
		data = partial.data
	}
	// Cobra can stop before reading --json, so inspect the original arguments.
	// Like normal flag parsing, the last explicit setting wins.
	jsonOutput := requestedJSON(cmd, args)
	if jsonOutput || data != nil {
		_ = writeErrorJSON(cmd.OutOrStdout(), err, data)
	}
	if jsonOutput {
		return
	}
	_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Error: %s\n", apperr.PayloadOf(err).Message)
	// Unclassified errors show only a generic message; the cause chain is for
	// logs, and ENBU_DEBUG puts it on stderr when someone is debugging.
	if debug {
		_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Debug: %v\n", err)
	}
}
