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
		Short: "Pull and decrypt secrets into .env, and the environment's files into the folder",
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
			cmd.PrintErrf("✓ Written %s (%d secrets)\n", written.Output, written.Count)
			for _, message := range written.Messages() {
				cmd.PrintErrln(message)
			}
			return nil
		},
	}

	cmd.Flags().BoolVar(&toStdout, "stdout", false, "Output to stdout instead of .env file")
	cmd.Flags().BoolVar(&replace, "replace", false, "Overwrite the output file even if it holds variables enbu does not store, and files enbu did not write")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "Save the environment's files at paths this computer has not saved before without asking")
	cmd.Flags().StringVarP(&envName, "env", "e", "", "Environment to use (overrides current)")
	return cmd
}
