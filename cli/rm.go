package cli

import (
	"github.com/enbu-net/enbu/app"
	"github.com/spf13/cobra"
)

func newRmCommand(a *app.App) *cobra.Command {
	var envName string

	cmd := &cobra.Command{
		Use:   "rm PATH...",
		Short: "Stop sharing files through the environment",
		Long: `Removes each file PATH from the environment. The copy in this folder stays.
Your teammates' next pull deletes theirs, unless they changed it.`,
		Args: appArgs(cobra.MinimumNArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			paths, err := folderPaths(a, args)
			if err != nil {
				return err
			}
			if err := a.RemoveFiles(cmd.Context(), app.Env(envName), paths); err != nil {
				return err
			}
			if jsonEnabled(cmd) {
				return writeJSON(cmd, map[string]any{
					"action":      "rm",
					"environment": resolvedEnvironmentName(cmd, a, envName),
					"files":       paths,
				})
			}
			for _, p := range paths {
				cmd.Printf("✓ Removed %s from the environment (the copy here stays)\n", p)
			}
			return nil
		},
	}

	cmd.Flags().StringVarP(&envName, "env", "e", "", "Environment to use (overrides current)")
	return cmd
}
