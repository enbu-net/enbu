package cli

import (
	"path/filepath"

	"github.com/enbu-net/enbu/app"
	"github.com/spf13/cobra"
)

func newDeleteCommand(a *app.App) *cobra.Command {
	var envName string
	var file string

	cmd := &cobra.Command{
		Use:   "delete KEY | delete --file PATH",
		Short: "Delete a secret or a file from the repository",
		Args: appArgs(func(cmd *cobra.Command, args []string) error {
			if file != "" {
				return cobra.NoArgs(cmd, args)
			}
			return cobra.ExactArgs(1)(cmd, args)
		}),
		RunE: func(cmd *cobra.Command, args []string) error {
			if file != "" {
				if err := a.DeleteFile(cmd.Context(), envName, filepath.ToSlash(file)); err != nil {
					return err
				}
				if jsonEnabled(cmd) {
					return writeJSON(cmd, map[string]any{
						"action":      "delete",
						"environment": resolvedEnvironmentName(cmd, a, envName),
						"file":        filepath.ToSlash(file),
					})
				}
				cmd.Printf("✓ Deleted file %s\n", filepath.ToSlash(file))
				return nil
			}
			if err := a.DeleteSecret(cmd.Context(), envName, args[0]); err != nil {
				return err
			}
			if jsonEnabled(cmd) {
				return writeJSON(cmd, map[string]any{
					"action":      "delete",
					"environment": resolvedEnvironmentName(cmd, a, envName),
					"key":         args[0],
				})
			}
			cmd.Printf("✓ Deleted %s\n", args[0])
			return nil
		},
	}

	cmd.Flags().StringVarP(&envName, "env", "e", "", "Environment to use (overrides current)")
	cmd.Flags().StringVar(&file, "file", "", "Delete the file kept at this path instead of a variable")
	return cmd
}
