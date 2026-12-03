package cli

import (
	"github.com/enbu-net/enbu/app"
	"github.com/spf13/cobra"
)

// pullFlags are the options of one `enbu pull`.
type pullFlags struct {
	toStdout, replace, yes bool
	envName                string
}

func newPullCommand(a *app.App) *cobra.Command {
	var f pullFlags
	cmd := &cobra.Command{
		Use:   "pull",
		Short: "Save the environment's files, its .env among them, in this folder",
		Long: `Saves each file of the environment at its place in the workspace folder. A file
at a path this computer has not saved before is saved only after you agree
(--yes agrees to all). A file you changed here, or one enbu did not write, is
left alone: send your change with 'enbu push', or take the environment's with
--replace. A file the environment no longer has is deleted, unless you changed
it.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			switch {
			case jsonEnabled(cmd):
				return f.json(cmd, a)
			case f.toStdout:
				dotenv, _, _, err := a.PullDotEnv(cmd.Context(), f.envName)
				if err != nil {
					return err
				}
				_, _ = cmd.OutOrStdout().Write(dotenv)
				return nil
			}
			return f.save(cmd, a)
		},
	}
	cmd.Flags().BoolVar(&f.toStdout, "stdout", false, "Print the environment's .env file instead of saving files")
	cmd.Flags().BoolVar(&f.replace, "replace", false, "Overwrite files changed here or not written by enbu with the environment's")
	cmd.Flags().BoolVarP(&f.yes, flagYes, "y", false, "Save the environment's files at paths this computer has not saved before without asking")
	cmd.Flags().StringVarP(&f.envName, flagEnv, "e", "", usageEnv)
	return cmd
}

// json saves like save but never asks: new paths wait for --yes. It reports
// paths only, never values, so a log of the response holds no secret.
func (f *pullFlags) json(cmd *cobra.Command, a *app.App) error {
	if f.toStdout {
		return invalidArgument("--stdout cannot be used with --json", nil)
	}
	written, err := a.PullToFolder(cmd.Context(), f.envName, app.PullOptions{Replace: f.replace, ConfirmAll: f.yes})
	if err != nil {
		return err
	}
	return writeJSON(cmd, map[string]any{
		keyEnvironment: resolvedEnvironmentName(cmd, a, f.envName),
		"output":       written.Output,
		"written":      nonNil(written.Files.Written),
		"pending":      nonNil(written.Files.Pending),
		"blocked":      nonNil(written.Files.Blocked),
		"removed":      nonNil(written.Files.Removed),
	}, app.WarningMessages(written.Files.Warnings)...)
}

// save writes the environment's files here, asking about new paths.
func (f *pullFlags) save(cmd *cobra.Command, a *app.App) error {
	written, err := a.PullToFolder(cmd.Context(), f.envName, app.PullOptions{Replace: f.replace, ConfirmAll: f.yes})
	if err != nil {
		return err
	}
	if written, err = confirmPendingFiles(cmd, a, f.envName, f.replace, written); err != nil {
		return err
	}
	messages := pullMessages(written)
	if len(messages) == 0 {
		messages = []string{"✓ Everything is up to date"}
	}
	for _, message := range messages {
		cmd.PrintErrln(message)
	}
	return nil
}
