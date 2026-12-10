package cli

import (
	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/spf13/cobra"
)

func newStorageCommand(a *app.App) *cobra.Command {
	cmd := &cobra.Command{Use: "storage", Short: "Show or migrate workspace storage", Args: appArgs(cobra.NoArgs), RunE: func(cmd *cobra.Command, _ []string) error {
		cfg, err := config.LoadProjectFrom(a.RepositoryDir)
		if err != nil {
			return err
		}
		if jsonEnabled(cmd) {
			return writeJSON(cmd, map[string]string{"url": cfg.Storage})
		}
		cmd.Println(cfg.Storage)
		return nil
	}}
	var paused bool
	migrate := &cobra.Command{Use: "migrate URL", Short: "Copy encrypted history and switch storage", Long: `Pause writes by every team member before migrating. Copies verified encrypted
history, checks the copy, and updates enbu.toml only after success. The old
storage is retained. Share the updated enbu.toml with every member before
resuming writes. The destination must be empty or contain only a partial copy
from this migration. S3 and plain-HTTP options go in the URL's query, as in
enbu init --storage.`, Args: appArgs(cobra.ExactArgs(1)), RunE: func(cmd *cobra.Command, args []string) error {
		if !paused {
			return invalidArgument("pause team writes, then pass --writes-paused", nil)
		}
		if err := a.ChangeStorage(cmd.Context(), args[0]); err != nil {
			return err
		}
		if jsonEnabled(cmd) {
			return writeJSON(cmd, map[string]string{"url": args[0]})
		}
		cmd.Println("Storage migrated. Share the updated enbu.toml with every member before resuming writes. The old storage was retained.")
		return nil
	}}
	migrate.Flags().BoolVar(&paused, "writes-paused", false, "Confirm that every team member has paused writes")
	cmd.AddCommand(migrate, newStorageUsageCommand(a), newStorageRefoundCommand(a))
	return cmd
}
