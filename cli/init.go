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
		}
		if result.Pending {
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "This folder already had a workspace, so this device asked to join it. Send this fingerprint to the admin who invited you (by chat or in person); they approve once it matches:\n  %s\nRun 'enbu join' to wait until they do (next time, 'enbu join' does both).\n", result.Fingerprint)
		} else if result.CanDecrypt != nil && !*result.CanDecrypt {
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), "Ask an existing member to run 'enbu push', then run 'enbu pull'.")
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
// leave a join request until it inherits the repository's access.
func ghcrAccessHint(result *app.InitResult) string {
	if !result.Founded || result.GHCRPackage == "" {
		return ""
	}
	owner, pkg := result.GHCROwner, result.GHCRPackage
	return fmt.Sprintf("GHCR created the package %s private to you. So that teammates can join, open it on GitHub (%s → Packages → %s → Package settings), grant teammates access. If the project is on GitHub, you can connect its repository and turn on 'Inherit access from repository'.", pkg, owner, pkg)
}
