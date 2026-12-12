package cli

import (
	"errors"
	"strings"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// Process is what the CLI takes from the process that runs it, so that
// nothing in the CLI reads the environment or the working folder itself and
// tests pass their own and run in parallel.
type Process struct {
	// Environ is the process environment (os.Environ in main): what
	// `enbu run` hands its command.
	Environ []string
	// Dir is the working folder, which paths on the command line are
	// relative to. Empty means the process's own.
	Dir string
}

// NewWithApp is New with an empty process environment.
func NewWithApp(version string, a *app.App) *cobra.Command { return New(version, a, Process{}) }

// New is the enbu command.
func New(version string, a *app.App, p Process) *cobra.Command {
	var (
		jsonOutput  bool
		showVersion bool
	)

	rootCmd := &cobra.Command{
		Use:           "enbu",
		Short:         "Keyless .env management with pluggable Identity and Storage",
		SilenceErrors: true,
		SilenceUsage:  true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if showVersion {
				if jsonEnabled(cmd) {
					return writeJSON(cmd, map[string]string{keyVersion: version})
				}
				cmd.Printf("%s version %s\n", cmd.Name(), version)
				return nil
			}
			return renderHelp(cmd)
		},
	}
	rootCmd.CompletionOptions.DisableDefaultCmd = true
	rootCmd.SetFlagErrorFunc(flagError)
	rootCmd.PersistentFlags().BoolVar(&jsonOutput, "json", false, "Output one JSON response")
	rootCmd.Flags().BoolVarP(&showVersion, "version", "v", false, "version for enbu")
	defaultHelp := rootCmd.HelpFunc()
	rootCmd.SetHelpFunc(func(cmd *cobra.Command, _ []string) {
		if jsonEnabled(cmd) {
			_ = writeJSON(cmd, commandHelp(cmd))
			return
		}
		defaultHelp(cmd, nil)
	})

	rootCmd.AddCommand(subcommands(version, a, rootCmd, p)...)
	rejectUnknownSubcommands(rootCmd)
	// pflag spells every boolean flag "--name[=true|false]"; the flags are
	// switches, so help shows them as such.
	rootCmd.SetUsageTemplate(strings.ReplaceAll(rootCmd.UsageTemplate(), "FlagUsages |", "FlagUsages | plainBoolFlags |"))

	return rootCmd
}

// subcommands are the commands of enbu, in the order help lists them.
func subcommands(version string, a *app.App, root *cobra.Command, p Process) []*cobra.Command {
	if inArtifactProject(a) {
		return artifactRootCommands(version, a, root, p)
	}
	return []*cobra.Command{
		newAuthCommand(a),
		newInitCommand(a),
		newJoinCommand(a),
		newStorageCommand(a),
		newIdentityCommand(version, a),
		newMemberCommand(a),
		newPolicyCommand(a),
		newDoctorCommand(a),
		newSwitchCommand(a),
		newStatusCommand(a),
		newArtifactCommand(a, p.Dir),
		newDiffCommand(a, p.Dir),
		newAddCommand(a, p.Dir),
		newPushCommand(a, p.Dir),
		newPullCommand(a),
		newRmCommand(a, p.Dir),
		newSetCommand(a, p.Dir),
		newUnsetCommand(a, p.Dir),
		newRunCommand(a, p),
		newResolveCommand(a),
		newHistoryCommand(a),
		newRPCCommand(version, a),
		newCompletionCommand(root),
	}
}

func init() { cobra.AddTemplateFunc("plainBoolFlags", plainBoolFlags) } //nolint:gochecknoinits // cobra template functions are global; registering once avoids a race between commands.

// plainBoolFlags drops pflag's "[=true|false]" from boolean flags and lines
// the descriptions up again. Each line of pflag's listing is a 6-column
// shorthand part, the flag, at least three spaces, then the description;
// a line whose flag part is blank continues the description above.
func plainBoolFlags(usages string) string {
	if !strings.Contains(usages, "[=true|false]") {
		return usages
	}
	type row struct{ flag, usage string }
	lines := strings.Split(strings.TrimRight(usages, "\n"), "\n")
	rows := make([]row, 0, len(lines))
	width := 0
	for _, line := range lines {
		if len(line) < 6 || strings.HasPrefix(line[6:], " ") {
			rows = append(rows, row{usage: strings.TrimLeft(line, " ")})
			continue
		}
		flag, usage, _ := strings.Cut(line[6:], "   ")
		flag = line[:6] + strings.Replace(flag, "[=true|false]", "", 1)
		rows = append(rows, row{flag: flag, usage: strings.TrimLeft(usage, " ")})
		width = max(width, len(flag))
	}
	var b strings.Builder
	for _, r := range rows {
		b.WriteString(r.flag)
		b.WriteString(strings.Repeat(" ", width-len(r.flag)+3))
		b.WriteString(r.usage)
		b.WriteByte('\n')
	}
	return b.String()
}

func appArgs(validate cobra.PositionalArgs) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if err := validate(cmd, args); err != nil {
			if cmd.HasSubCommands() && len(args) > 0 {
				return unknownCommand(cmd, args[0], err)
			}
			return apperr.Wrap(apperr.CodeUsageInvalid, "invalid command arguments", err, apperr.Params{"usage": cmd.UseLine()})
		}
		return nil
	}
}

// rejectUnknownSubcommands gives every command group an argument check, so
// a mistyped subcommand is reported as one. Without it cobra either runs the
// group's own help or returns an unclassified error that reads as an
// unexpected failure.
func rejectUnknownSubcommands(cmd *cobra.Command) {
	if cmd.HasSubCommands() && cmd.Args == nil {
		cmd.Args = appArgs(cobra.NoArgs)
	}
	for _, sub := range cmd.Commands() {
		rejectUnknownSubcommands(sub)
	}
}

// unknownCommand names the closest command, never the word that was typed:
// it may be a secret given in the wrong place, and errors end up in logs.
func unknownCommand(cmd *cobra.Command, typed string, cause error) error {
	if cmd.SuggestionsMinimumDistance <= 0 {
		cmd.SuggestionsMinimumDistance = 2
	}
	if suggestions := cmd.SuggestionsFor(typed); len(suggestions) > 0 {
		return apperr.Wrap(apperr.CodeUnknownCommandSuggestion, "unknown command", cause, apperr.Params{"suggestion": cmd.CommandPath() + " " + suggestions[0]})
	}
	return apperr.Wrap(apperr.CodeUnknownCommand, "unknown command", cause, apperr.Params{keyCommand: cmd.CommandPath()})
}

// flagError names a flag only when it is one enbu defines, and never its
// value, for the same reason.
func flagError(cmd *cobra.Command, err error) error {
	var notExist *pflag.NotExistError
	var required *pflag.ValueRequiredError
	var invalid *pflag.InvalidValueError
	switch {
	case errors.As(err, &notExist):
		return apperr.Wrap(apperr.CodeFlagUnknown, "unknown flag", err, apperr.Params{keyCommand: cmd.CommandPath()})
	case errors.As(err, &required):
		return apperr.Wrap(apperr.CodeFlagInvalid, "flag needs a value", err, apperr.Params{keyCommand: cmd.CommandPath(), "flag": "--" + required.GetFlag().Name})
	case errors.As(err, &invalid):
		return apperr.Wrap(apperr.CodeFlagInvalid, "invalid flag value", err, apperr.Params{keyCommand: cmd.CommandPath(), "flag": "--" + invalid.GetFlag().Name})
	}
	return apperr.Wrap(apperr.CodeUsageInvalid, "invalid command options", err, apperr.Params{"usage": cmd.UseLine()})
}

func invalidArgument(message string, cause error) error {
	if cause == nil {
		return apperr.New(apperr.CodeInvalidArgument, message, nil)
	}
	return apperr.Wrap(apperr.CodeInvalidArgument, message, cause, nil)
}
