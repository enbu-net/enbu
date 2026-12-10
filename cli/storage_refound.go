package cli

import (
	"github.com/enbu-net/enbu/app"
	"github.com/spf13/cobra"
)

const mib = 1 << 20

// cmdUsage names the command that shows the member history's usage.
const cmdUsage = "usage"

func newStorageUsageCommand(a *app.App) *cobra.Command {
	return &cobra.Command{Use: cmdUsage, Short: "Show how close the member history is to its limits", Long: `Every member, role and policy change adds to the workspace's Control history,
which a device reads in full. Past its limits nobody can open the workspace.
From 80%, an admin runs 'enbu storage refound'.`, Args: appArgs(cobra.NoArgs), RunE: func(cmd *cobra.Command, _ []string) error {
		usage, err := a.ControlUsage(cmd.Context())
		if err != nil {
			return err
		}
		var warnings []string
		if usage.NearLimit {
			warnings = append(warnings, msgNearControlLimit)
		}
		if jsonEnabled(cmd) {
			return writeJSON(cmd, usage, warnings...)
		}
		cmd.Printf("Member history: %d of %d changes, %.1f of %d MiB\n", usage.Controls, usage.MaxControls, float64(usage.Bytes)/mib, usage.MaxBytes/mib)
		for _, w := range warnings {
			cmd.PrintErrln(w)
		}
		return nil
	}}
}

// msgNearControlLimit says what an admin does once the history reached 80%.
const msgNearControlLimit = "The member history is near its limit. An admin should run 'enbu storage refound' to start it over."

func newStorageRefoundCommand(a *app.App) *cobra.Command {
	return &cobra.Command{Use: "refound [URL]", Short: "Found the workspace again in new storage, without its history", Long: `Founds the workspace again in new storage, from the current members, roles,
environments and policy, with the current content of every environment and
none of the history. Use it when 'enbu storage usage' nears its limits.
Every member's device moves there by itself on its next command; nobody needs
a new enbu.toml or invite code. An environment this device may not read or
write moves when a member who may write it next runs enbu. The old storage
keeps the history. URL defaults to the current one with a number added.`, Args: appArgs(cobra.MaximumNArgs(1)), RunE: func(cmd *cobra.Command, args []string) error {
		url := ""
		if len(args) == 1 {
			url = args[0]
		}
		result, err := a.RefoundWorkspace(cmd.Context(), url)
		if err != nil {
			return err
		}
		if jsonEnabled(cmd) {
			return writeJSON(cmd, result)
		}
		cmd.Printf("Founded the workspace again at %s and moved %d environment(s).\n", result.Storage, result.Carried)
		if result.Left > 0 {
			cmd.Printf("%d environment(s) move when a member who may write them next runs enbu.\n", result.Left)
		}
		if result.GHCRSettingsURL != "" {
			cmd.Printf("GHCR made the new package private to you. Let your teammates in: %s\n", result.GHCRSettingsURL)
		}
		return nil
	}}
}
