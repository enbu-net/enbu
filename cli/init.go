package cli

import (
	"fmt"

	"github.com/enbu-net/enbu/app"
	"github.com/spf13/cobra"
)

func newInitCommand(a *app.App) *cobra.Command {
	var acceptNewGenesis bool
	var name, storage string
	cmd := &cobra.Command{Use: "init", Short: "Start a new workspace (to join one, use enbu join)", Args: appArgs(cobra.NoArgs), RunE: func(cmd *cobra.Command, _ []string) error {
		opts := app.InitOptions{AcceptNewGenesis: acceptNewGenesis, Name: name}
		if cmd.Flags().Changed(flagStorage) {
			opts.Storage = &storage
		}
		result, err := a.InitializeRepository(cmd.Context(), opts)
		if err != nil {
			return err
		}
		if jsonEnabled(cmd) {
			return writeJSON(cmd, result, app.WarningMessages(result.Warnings)...)
		}
		_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Workspace: %s\nStorage: %s\nDevice: %s\nFingerprint: %s\n", result.WorkspaceID, result.Storage, result.Name, result.Fingerprint)
		if result.ReplacedGenesis != "" {
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Trust root replaced:\n  was %s\n  now %s\n", result.ReplacedGenesis, result.ControlGenesis)
		}
		for _, warning := range app.WarningMessages(result.Warnings) {
			cmd.PrintErrln(warning)
		}
		if hint := ghcrAccessHint(result); hint != "" {
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), hint)
		}
		if result.Founded {
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), "To add a teammate, send them the code from 'enbu member invite'.")
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), secondDeviceHint)
		}
		if result.Pending {
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "This folder already had a workspace, so this device asked to join it. Send this fingerprint to the admin who invited you (by chat or in person); they approve once it matches:\n  %s\nRun 'enbu join' to wait until they do (next time, 'enbu join' does both).\n", result.Fingerprint)
		} else if result.CanDecrypt != nil && !*result.CanDecrypt {
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), "This device cannot read the environment yet. Ask an admin to give it a role that reads it, or a member to run 'enbu push', then run 'enbu pull'.")
		}
		return nil
	}}
	cmd.Flags().StringVar(&storage, flagStorage, "", "Storage URL for a new workspace, options in its query: s3://bucket/prefix?region=REGION&endpoint=URL&path_style=true, oci://host/repo?plain_http=true (default: GHCR from the GitHub origin remote)")
	cmd.Flags().StringVar(&name, flagName, "", "Name admins see for this device (default: user@computer)")
	cmd.Flags().BoolVar(&acceptNewGenesis, "accept-new-genesis", false, "Trust the control_genesis in enbu.toml although this device trusted another one (only after an admin confirms the workspace was re-created)")
	return cmd
}

// ghcrAccessHint tells the founder of a GHCR workspace how to let teammates
// in: GHCR creates the package private to its creator, so others cannot even
// leave a join request until they get access to it.
func ghcrAccessHint(result *app.InitResult) string {
	if !result.Founded || result.GHCRPackage == "" {
		return ""
	}
	where := result.GHCRSettingsURL
	if where == "" {
		where = "GitHub → " + result.GHCROwner + " → Packages → " + result.GHCRPackage + " → Package settings"
	}
	return fmt.Sprintf("GHCR created the package %s private to you. So that teammates can join, give them access on GitHub (or, if the project is on GitHub, connect its repository and turn on 'Inherit access from repository'):\n  %s", result.GHCRPackage, where)
}

// secondDeviceHint is shown to a founder: only this device can read the
// workspace, and losing it would lose every value.
const secondDeviceHint = "Only this device can read the workspace now. If you lose it, nobody can. Join from a second device of yours, or invite a teammate, soon."
