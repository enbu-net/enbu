package cli

import (
	"github.com/enbu-net/enbu/app"
	"github.com/spf13/cobra"
)

func newPullCommand(a *app.App) *cobra.Command {
	var toStdout bool
	var replace bool
	var envName string
	var yes bool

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
			if jsonEnabled(cmd) {
				if toStdout {
					return invalidArgument("--stdout cannot be used with --json", nil)
				}
				result, err := a.PullSecretsData(cmd.Context(), envName)
				if err != nil {
					return err
				}
				return writeJSON(cmd, map[string]any{
					"environment": result.Environment,
					"count":       len(result.Secrets),
					"secrets":     result.Secrets,
					"files":       result.Files,
				})
			}

			if toStdout {
				dotenv, _, _, err := a.PullSecrets(cmd.Context(), envName)
				if err != nil {
					return err
				}
				_, _ = cmd.OutOrStdout().Write(dotenv)
				return nil
			}

			written, err := a.PullToFolder(cmd.Context(), envName, app.PullOptions{Replace: replace, ConfirmAll: yes})
			if err != nil {
				return err
			}
			if written, err = confirmPendingFiles(cmd, a, envName, replace, written); err != nil {
				return err
			}
			messages := written.Messages()
			if len(messages) == 0 {
				messages = []string{"✓ Everything is up to date"}
			}
			for _, message := range messages {
				cmd.PrintErrln(message)
			}
			return nil
		},
	}

	cmd.Flags().BoolVar(&toStdout, "stdout", false, "Print the environment's .env file instead of saving files")
	cmd.Flags().BoolVar(&replace, "replace", false, "Overwrite files changed here or not written by enbu with the environment's")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "Save the environment's files at paths this computer has not saved before without asking")
	cmd.Flags().StringVarP(&envName, "env", "e", "", "Environment to use (overrides current)")
	return cmd
}
