package cli

import (
	"github.com/enbu-net/enbu/app"
	"github.com/spf13/cobra"
)

func newAddCommand(a *app.App) *cobra.Command {
	var envName string

	cmd := &cobra.Command{
		Use:   "add PATH...",
		Short: "Share files of this folder through the environment",
		Long: `Adds each file PATH, a .env as much as a certificate or a config file, to the
environment, which keeps them encrypted (up to 64 KiB each, 1 MiB for all). The
paths are relative to the workspace folder, and the files must be inside it: a
pull saves each one at the same place on your teammates' computers.

After that, change the files here and send the changes with 'enbu push'.`,
		Args: appArgs(cobra.MinimumNArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			paths, err := folderPaths(a, args)
			if err != nil {
				return err
			}
			result, err := a.PushFiles(cmd.Context(), app.Env(envName), app.PushOptions{Paths: paths})
			if err != nil {
				return err
			}
			if jsonEnabled(cmd) {
				return writeJSON(cmd, map[string]any{
					"action":      "add",
					"environment": resolvedEnvironmentName(cmd, a, envName),
					"files":       paths,
					"pushed":      result.Pushed,
					"merged":      result.Merged,
				})
			}
			for _, p := range paths {
				cmd.Printf("✓ Added %s\n", p)
			}
			return nil
		},
	}

	cmd.Flags().StringVarP(&envName, "env", "e", "", "Environment to use (overrides current)")
	return cmd
}
