package cli

import (
	"fmt"
	"strings"

	"github.com/enbu-net/enbu/app"
	"github.com/spf13/cobra"
)

func newInitCommand(a *app.App) *cobra.Command {
	var acceptNewGenesis bool
	var name, invite string
	cmd := &cobra.Command{Use: "init", Short: "Initialize or join a workspace", Args: appArgs(cobra.NoArgs), RunE: func(cmd *cobra.Command, _ []string) error {
		if invite != "" {
			if err := a.AcceptInvite(invite); err != nil {
				return err
			}
		}
		result, err := a.InitializeRepository(cmd.Context(), app.InitOptions{AcceptNewGenesis: acceptNewGenesis, Name: name})
		if err != nil {
			return err
		}
		if jsonEnabled(cmd) {
			return writeJSON(cmd, result, result.Warnings...)
		}
		_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Workspace: %s\nStorage: %s\nDevice: %s\nRecipient: %s\n", result.WorkspaceID, result.Storage, result.Name, result.PublicKey)
		if result.ReplacedGenesis != "" {
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Trust root replaced:\n  was %s\n  now %s\n", result.ReplacedGenesis, result.ControlGenesis)
		}
		for _, warning := range result.Warnings {
			cmd.PrintErrln(warning)
		}
		if hint := ghcrAccessHint(result); hint != "" {
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), hint)
		}
		if result.Founded {
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), "To add a teammate, send them the code from 'enbu member invite'.")
		}
		if result.Pending {
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Waiting for approval. Send this fingerprint to the admin who invited you (by chat or in person); they approve once it matches:\n  %s\n", result.Fingerprint)
		} else if result.CanDecrypt != nil && !*result.CanDecrypt {
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), "Ask an existing member to run 'enbu sync', then run 'enbu pull'.")
		}
		return nil
	}}
	cmd.Flags().StringVar(&a.StorageURL, "storage", a.StorageURL, "Storage URL for a new workspace, options in its query: s3://bucket/prefix?region=REGION&endpoint=URL&path_style=true, oci://host/repo?plain_http=true (default: GHCR from the GitHub origin remote)")
	cmd.Flags().StringVar(&invite, "invite", "", "Join the workspace of an invite code from 'enbu member invite' (writes enbu.toml here)")
	cmd.Flags().StringVar(&name, "name", "", "Name admins see for this device (default: user@computer)")
	cmd.Flags().BoolVar(&acceptNewGenesis, "accept-new-genesis", false, "Trust the control_genesis in enbu.toml although this device trusted another one (only after an admin confirms the workspace was re-created)")
	return cmd
}

// ghcrAccessHint tells the founder of a GHCR workspace how to let teammates
// in: GHCR creates the package private to its creator, so others cannot even
// leave a join request until it inherits the repository's access.
func ghcrAccessHint(result *app.InitResult) string {
	path, ok := strings.CutPrefix(result.Storage, "oci://ghcr.io/")
	if !result.Founded || !ok {
		return ""
	}
	owner, pkg, _ := strings.Cut(path, "/")
	return fmt.Sprintf("GHCR created the package %s private to you. So that teammates can join, open it on GitHub (%s → Packages → %s → Package settings), grant teammates access. If the project is on GitHub, you can connect its repository and turn on 'Inherit access from repository'.", pkg, owner, pkg)
}
