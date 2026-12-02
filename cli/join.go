package cli

import (
	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/auth"
	"github.com/enbu-net/enbu/pkg/clock"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/spf13/cobra"
)

type joinDeps struct {
	authLoginDeps
	signedIn func() bool
}

func newJoinCommand(a *app.App) *cobra.Command {
	return newJoinCommandWithDeps(a, joinDeps{
		login: auth.Client{Clock: clock.New(), Accounts: accounts(a)}.Login, openBrowser: auth.OpenBrowser,
		signedIn: func() bool {
			if auth.TokenFromEnvironment() != nil {
				return true
			}
			_, err := accounts(a).Load()
			return !apperr.Is(err, apperr.CodeNotAuthenticated)
		},
	})
}

func newJoinCommandWithDeps(a *app.App, deps joinDeps) *cobra.Command {
	var name string
	cmd := &cobra.Command{
		Use:   "join [CODE]",
		Short: "Join a workspace with an invite code and wait for approval",
		Long: `Joins the workspace of an invite code from 'enbu member invite' (or of the
enbu.toml in this folder), signs in to GitHub first when the workspace is on
GHCR, and shows this device's fingerprint. Send the fingerprint to the admin
who invited you; join waits until they approve this device. Stopping the wait
is safe: run 'enbu join' again to keep waiting.`,
		Args: appArgs(cobra.MaximumNArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 {
				if err := a.AcceptInvite(cmd.Context(), args[0]); err != nil {
					return err
				}
			}
			if err := deps.prepareJoin(cmd, a); err != nil {
				return err
			}
			result, err := a.InitializeRepository(cmd.Context(), app.InitOptions{Name: name})
			if err != nil {
				return err
			}
			for _, warning := range result.Warnings {
				cmd.PrintErrln(warning)
			}
			if result.Pending {
				cmd.PrintErrf("Send this fingerprint to the admin who invited you (by chat or in person); they approve once it matches:\n  %s\n", result.Fingerprint)
				cmd.PrintErrln("Waiting for approval... (Ctrl-C stops waiting; run 'enbu join' again to keep waiting.)")
				if err := a.WaitForApproval(cmd.Context()); err != nil {
					return err
				}
			}
			return reportJoined(cmd, result)
		},
	}
	cmd.Flags().StringVar(&name, flagName, "", "Name admins see for this device (default: user@computer)")
	return cmd
}

// prepareJoin checks that enbu.toml names a workspace, and signs in to
// GitHub first when the workspace is on GHCR.
func (deps joinDeps) prepareJoin(cmd *cobra.Command, a *app.App) error {
	cfg, err := config.LoadProjectFrom(a.RepositoryDir)
	if err != nil {
		return err
	}
	// Without a trust root there is nothing to join, and init would found a
	// second workspace instead.
	if cfg.ControlGenesis == "" {
		return apperr.New(apperr.CodeNotInitialized, "enbu.toml names no workspace to join", nil)
	}
	if app.UsesGitHubLogin(cfg.Storage) && !deps.signedIn() {
		humanErrorf(cmd, "This workspace is on GHCR. Sign in to GitHub first.\n")
		if _, err := signInWithDeviceFlow(cmd, deps.authLoginDeps); err != nil {
			return err
		}
	}
	return nil
}

func reportJoined(cmd *cobra.Command, result *app.InitResult) error {
	if jsonEnabled(cmd) {
		return writeJSON(cmd, map[string]any{
			"workspace_id": result.WorkspaceID,
			keyDevice:      result.Name,
			keyFingerprint: result.Fingerprint,
			"approved":     true,
		})
	}
	if result.Pending {
		humanPrintf(cmd, "✓ Approved. Run 'enbu pull' to get the secrets.\n")
	} else {
		humanPrintf(cmd, "✓ This device is already a member. Run 'enbu pull' to get the secrets.\n")
	}
	return nil
}
