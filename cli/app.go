package cli

import (
	"errors"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

func NewWithApp(version string, a *app.App) *cobra.Command {
	// Flags belong to one command invocation. Sharing a service between commands
	// must not mutate another invocation's storage override.
	commandApp := *a
	a = &commandApp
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
					return writeJSON(cmd, map[string]string{"version": version})
				}
				cmd.Printf("%s version %s\n", cmd.Name(), version)
				return nil
			}
			return renderHelp(cmd)
		},
	}
	rootCmd.CompletionOptions.DisableDefaultCmd = true
	rootCmd.SetFlagErrorFunc(flagError)
	rootCmd.PersistentFlags().StringVar(&a.StorageURL, "storage", a.StorageURL, "Storage URL (overrides enbu.toml)")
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

	rootCmd.AddCommand(
		newAuthCommand(a),
		newInitCommand(a),
		newStorageCommand(a),
		newIdentityCommand(version, a),
		newMemberCommand(a),
		newDoctorCommand(a),
		newSwitchCommand(a),
		newAddCommand(a),
		newEditCommand(a),
		newDeleteCommand(a),
		newImportCommand(a),
		newRunCommand(a),
		newPullCommand(a),
		newSyncCommand(a),
		newResolveCommand(a),
		newHistoryCommand(a),
		newRPCCommand(version, a),
		newCompletionCommand(rootCmd),
	)
	rejectUnknownSubcommands(rootCmd)

	return rootCmd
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
	return apperr.Wrap(apperr.CodeUnknownCommand, "unknown command", cause, apperr.Params{"command": cmd.CommandPath()})
}

// flagError names a flag only when it is one enbu defines, and never its
// value, for the same reason.
func flagError(cmd *cobra.Command, err error) error {
	var notExist *pflag.NotExistError
	var required *pflag.ValueRequiredError
	var invalid *pflag.InvalidValueError
	switch {
	case errors.As(err, &notExist):
		return apperr.Wrap(apperr.CodeFlagUnknown, "unknown flag", err, apperr.Params{"command": cmd.CommandPath()})
	case errors.As(err, &required):
		return apperr.Wrap(apperr.CodeFlagInvalid, "flag needs a value", err, apperr.Params{"command": cmd.CommandPath(), "flag": "--" + required.GetFlag().Name})
	case errors.As(err, &invalid):
		return apperr.Wrap(apperr.CodeFlagInvalid, "invalid flag value", err, apperr.Params{"command": cmd.CommandPath(), "flag": "--" + invalid.GetFlag().Name})
	}
	return apperr.Wrap(apperr.CodeUsageInvalid, "invalid command options", err, apperr.Params{"usage": cmd.UseLine()})
}

func invalidArgument(message string, cause error) error {
	if cause == nil {
		return apperr.New(apperr.CodeInvalidArgument, message, nil)
	}
	return apperr.Wrap(apperr.CodeInvalidArgument, message, cause, nil)
}
