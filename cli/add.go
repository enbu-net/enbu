package cli

import (
	"github.com/enbu-net/enbu/app"
	"github.com/spf13/cobra"
)

func newAddCommand(a *app.App) *cobra.Command {
	var envName string
	var valueFile string
	var file, as string

	cmd := &cobra.Command{
		Use:   "add KEY [VALUE] | add --file PATH [--as PATH]",
		Short: "Add a secret or a file to the repository",
		Long: "Without VALUE the value is read from stdin (a hidden prompt on a terminal) or from --value-file, so it stays out of shell history.\n\n" +
			"With --file the environment keeps the file PATH (up to 64 KiB, 1 MiB for all files), replacing the one it held there. A pull saves it at the same place in the workspace folder, or where --as says.",
		Args: appArgs(func(cmd *cobra.Command, args []string) error {
			if file != "" {
				return cobra.NoArgs(cmd, args)
			}
			return cobra.RangeArgs(1, 2)(cmd, args)
		}),
		RunE: func(cmd *cobra.Command, args []string) error {
			if file != "" {
				return addFile(cmd, a, envName, file, as)
			}
			if as != "" {
				return invalidArgument("--as needs --file", nil)
			}
			value, err := secretValue(cmd, args, valueFile)
			if err != nil {
				return err
			}
			if err := a.AddSecret(cmd.Context(), envName, args[0], value); err != nil {
				return err
			}
			if jsonEnabled(cmd) {
				return writeJSON(cmd, map[string]any{
					"action":      "add",
					"environment": resolvedEnvironmentName(cmd, a, envName),
					"key":         args[0],
				})
			}
			cmd.Printf("✓ Added %s\n", args[0])
			return nil
		},
	}

	cmd.Flags().StringVarP(&envName, "env", "e", "", "Environment to use (overrides current)")
	cmd.Flags().StringVar(&valueFile, "value-file", "", "Read the value from this file (\"-\" for stdin)")
	cmd.Flags().StringVar(&file, "file", "", "Keep this file in the environment instead of a variable")
	cmd.Flags().StringVar(&as, "as", "", "With --file: where a pull saves the file, relative to the workspace folder")
	return cmd
}

func addFile(cmd *cobra.Command, a *app.App, envName, local, as string) error {
	target, err := environmentFilePath(a, local, as)
	if err != nil {
		return err
	}
	data, err := readEnvironmentFile(local)
	if err != nil {
		return err
	}
	if err := a.AddFile(cmd.Context(), envName, target, data); err != nil {
		return err
	}
	if jsonEnabled(cmd) {
		return writeJSON(cmd, map[string]any{
			"action":      "add",
			"environment": resolvedEnvironmentName(cmd, a, envName),
			"file":        target,
		})
	}
	cmd.Printf("✓ Added file %s\n", target)
	return nil
}
