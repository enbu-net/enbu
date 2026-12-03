package cli

import (
	"github.com/enbu-net/enbu/app"
	"github.com/spf13/cobra"
)

// fileStateText says what each state of a file means and what to do.
var fileStateText = map[app.FileCondition]string{
	app.FileSynced:    "up to date",
	app.FileChanged:   "changed here (push sends it)",
	app.FileOutdated:  "changed by others (pull brings it)",
	app.FileDiverged:  "changed here and by others (push merges them where it can)",
	app.FileNew:       "not here yet (pull saves it)",
	app.FileMissing:   "deleted here (pull brings it back; rm removes it for everyone)",
	app.FileUntracked: "a file enbu did not write is here (push sends it; pull --replace takes the environment's)",
	app.FileRemoved:   "removed from the environment (pull deletes the copy here)",
}

func newStatusCommand(a *app.App) *cobra.Command {
	var envName string

	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show how the files here compare with the environment",
		Args:  appArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, args []string) error {
			status, err := a.FileStatus(cmd.Context(), envName)
			if err != nil {
				return err
			}
			if jsonEnabled(cmd) {
				return writeJSON(cmd, status)
			}
			cmd.Printf("Environment: %s\n", status.Environment)
			if len(status.Files) == 0 {
				cmd.Printf("No files yet. Share one with: enbu add %s\n", status.Output)
				return nil
			}
			width := 0
			for _, f := range status.Files {
				width = max(width, len(f.Path))
			}
			for _, f := range status.Files {
				cmd.Printf("  %-*s  %s\n", width, f.Path, fileStateText[f.State])
			}
			return nil
		},
	}

	cmd.Flags().StringVarP(&envName, flagEnv, "e", "", usageEnv)
	return cmd
}
