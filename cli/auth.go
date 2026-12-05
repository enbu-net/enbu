package cli

import (
	"context"
	"errors"
	"io/fs"
	"strings"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/auth"
	"github.com/enbu-net/enbu/pkg/clock"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/identity"
	"github.com/enbu-net/enbu/pkg/winbridge"
	"github.com/spf13/cobra"
)

type authLoginDeps struct {
	login       func(context.Context, auth.DevicePrompter) (*auth.StoredToken, error)
	openBrowser func(string) error
	// envToken is GITHUB_TOKEN, which stands in for a sign-in; nil is none.
	envToken func() *auth.StoredToken
}

type authStatusDeps struct {
	loadToken func() (*auth.StoredToken, error)
	accounts  func() ([]string, string, error)
	// envToken is GITHUB_TOKEN, which hides the saved accounts; nil is none.
	envToken func() *auth.StoredToken
	// identityInfo is this device's identity in the workspace here.
	identityInfo func(context.Context) (identity.PublicInfo, error)
}

func newAuthCommand(a *app.App) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "auth",
		Short: "Manage authentication with GitHub",
		RunE: func(cmd *cobra.Command, args []string) error {
			return renderHelp(cmd)
		},
	}

	cmd.AddCommand(
		newAuthLoginCommand(a),
		newAuthLogoutCommand(a),
		newAuthSwitchCommand(a),
		newAuthStatusCommand(a),
		newAuthResetCommand(a.Accounts.Reset),
	)

	return cmd
}

func newAuthLoginCommand(a *app.App) *cobra.Command {
	return newAuthLoginCommandWithDeps(authLoginDeps{
		login:       auth.Client{Clock: clock.New(), Accounts: a.Accounts}.Login,
		openBrowser: auth.OpenBrowser,
		envToken:    a.Accounts.EnvToken,
	})
}

func newAuthLoginCommandWithDeps(deps authLoginDeps) *cobra.Command {
	return &cobra.Command{
		Use:   "login",
		Short: "Authenticate with GitHub, adding an account",
		Long: `Authenticate with GitHub through the Device Flow: enter the code shown at
github.com/login/device, from any browser, so this works over SSH too. The code
goes to stderr, so --json output stays clean. Signing in with another account
adds it beside the accounts already signed in and makes it the one in use;
switch back with 'enbu auth switch'.`,
		Args: appArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, args []string) error {
			var token *auth.StoredToken
			if deps.envToken != nil {
				token = deps.envToken()
			}
			var err error
			if token == nil {
				token, err = signInWithDeviceFlow(cmd, deps)
			}
			if err != nil {
				return err
			}

			if jsonEnabled(cmd) {
				return writeJSON(cmd, map[string]any{
					keyAuthenticated: true,
					keyUsername:      token.Username,
				})
			}
			cmd.Printf("✓ Authenticated as: %s\n", token.Username)
			return nil
		},
	}
}

// signInWithDeviceFlow signs in through the Device Flow. The code goes to stderr, so
// --json output stays clean.
func signInWithDeviceFlow(cmd *cobra.Command, deps authLoginDeps) (*auth.StoredToken, error) {
	return deps.login(cmd.Context(), func(device auth.DeviceAuthorization) error {
		cmd.PrintErrf("Enter the code %s at %s\n", device.UserCode, device.VerificationURI)
		if err := deps.openBrowser(device.VerificationURI); err != nil {
			cmd.PrintErrln("Could not open the browser automatically; open the URL above manually.")
		}
		cmd.PrintErrln("Waiting for authorization...")
		return nil
	})
}

func newAuthLogoutCommand(a *app.App) *cobra.Command {
	cmd := newAuthLogoutCommandWithDelete(a.Accounts.Delete)
	if winbridge.InWSL() {
		cmd.Short = "Sign out of the GitHub account named by --user"
		cmd.Flags().Lookup("user").Usage = "GitHub login to sign out of (required on WSL)"
	}
	return cmd
}

func newAuthLogoutCommandWithDelete(deleteAccount func(login string) error) *cobra.Command {
	var login string
	cmd := &cobra.Command{
		Use:   "logout",
		Short: "Sign out of the GitHub account in use, or of --user",
		Args:  appArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := deleteAccount(login); err != nil {
				return err
			}

			if jsonEnabled(cmd) {
				return writeJSON(cmd, map[string]any{
					"logged_out":            true,
					"private_key_preserved": true,
				})
			}
			cmd.Println("✓ Logged out successfully.")
			cmd.Println("  Note: Your repository Identity is preserved.")
			return nil
		},
	}
	cmd.Flags().StringVar(&login, "user", "", "GitHub login to sign out of (default: the account in use)")
	return cmd
}

func newAuthSwitchCommand(a *app.App) *cobra.Command {
	return newAuthSwitchCommandWithDeps(a.Accounts.Switch)
}

func newAuthSwitchCommandWithDeps(switchAccount func(login string) (*auth.StoredToken, error)) *cobra.Command {
	return &cobra.Command{
		Use:   "switch LOGIN",
		Short: "Use another signed-in GitHub account",
		Long: `Use another GitHub account that 'enbu auth login' signed in with. The choice
belongs to enbu's data directory, so another XDG_DATA_HOME keeps its own.
GITHUB_TOKEN, when set, is used instead of any account.`,
		Args: appArgs(cobra.ExactArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			token, err := switchAccount(args[0])
			if err != nil {
				return err
			}
			if jsonEnabled(cmd) {
				return writeJSON(cmd, map[string]any{keyUsername: token.Username})
			}
			cmd.Printf("✓ Using GitHub account: %s\n", token.Username)
			return nil
		},
	}
}

func newAuthResetCommand(reset func() error) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use: "reset", Short: "Reset GitHub accounts in the selected credential store", Args: appArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !yes {
				return invalidArgument("reset removes all saved GitHub accounts from the selected store; pass --yes to confirm", nil)
			}
			if err := reset(); err != nil {
				return err
			}
			if jsonEnabled(cmd) {
				return writeJSON(cmd, map[string]bool{"completed": true})
			}
			cmd.Println("GitHub credentials reset. Run 'enbu auth login' to sign in again.")
			return nil
		},
	}
	cmd.Flags().BoolVar(&yes, flagYes, false, "Confirm reset of accounts in the selected credential store")
	return cmd
}

func newAuthStatusCommand(a *app.App) *cobra.Command {
	return newAuthStatusCommandWithDeps(a, authStatusDeps{
		loadToken:    a.Accounts.Load,
		accounts:     a.Accounts.List,
		envToken:     a.Accounts.EnvToken,
		identityInfo: identityInfo(a),
	})
}

func newAuthStatusCommandWithDeps(a *app.App, deps authStatusDeps) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show authentication and environment status",
		RunE: func(cmd *cobra.Command, args []string) error {
			return deps.run(cmd, a)
		},
	}
}

func (deps authStatusDeps) run(cmd *cobra.Command, a *app.App) error {
	token, err := deps.loadToken()
	if apperr.Is(err, apperr.CodeNotAuthenticated) {
		return notLoggedIn(cmd)
	}
	if err != nil {
		return err
	}
	humanPrintf(cmd, "Auth: logged in as %s\n", token.Username)
	accounts := deps.savedAccounts()
	if len(accounts) > 1 {
		humanPrintf(cmd, "Accounts: %s (switch with 'enbu auth switch LOGIN')\n", strings.Join(accounts, ", "))
	}
	status := map[string]any{
		keyAuthenticated:     true,
		keyUsername:          token.Username,
		"accounts":           accounts,
		"repository":         nil,
		"public_key":         nil,
		"config_initialized": nil,
	}
	owner, repo, err := a.RepoDetector(cmd.Context(), a.RepositoryDir)
	if err != nil {
		if jsonEnabled(cmd) {
			return writeJSON(cmd, status)
		}
		cmd.Println("Repo: not in a git repository")
		return nil
	}
	humanPrintf(cmd, "Repo: %s/%s\n", owner, repo)
	status["repository"] = map[string]string{"owner": owner, "name": repo}
	status["public_key"] = deps.identityKey(cmd)
	_, err = config.LoadProjectFrom(a.RepositoryDir)
	status["config_initialized"] = err == nil
	if err == nil {
		humanPrintf(cmd, "Config: enbu.toml found\n")
	} else {
		humanPrintf(cmd, "Config: not initialized\n")
	}
	if jsonEnabled(cmd) {
		return writeJSON(cmd, status)
	}
	return nil
}

func notLoggedIn(cmd *cobra.Command) error {
	if jsonEnabled(cmd) {
		return writeJSON(cmd, map[string]any{
			keyAuthenticated:     false,
			keyUsername:          nil,
			"repository":         nil,
			"public_key":         nil,
			"config_initialized": nil,
		})
	}
	cmd.Println("Auth: not logged in")
	cmd.Println("  Run 'enbu auth login' to authenticate with GitHub")
	return nil
}

// savedAccounts lists the signed-in accounts, none while GITHUB_TOKEN
// overrides them.
func (deps authStatusDeps) savedAccounts() []string {
	if deps.accounts == nil || (deps.envToken != nil && deps.envToken() != nil) {
		return []string{}
	}
	if logins, _, err := deps.accounts(); err == nil && logins != nil {
		return logins
	}
	return []string{}
}

// identityInfo reads this device's identity, or is nil without an identity
// store.
func identityInfo(a *app.App) func(context.Context) (identity.PublicInfo, error) {
	if a.Identities == nil {
		return nil
	}
	return a.IdentityInfo
}

// identityKey prints this device's identity and returns its recipient, or
// nil without one.
func (deps authStatusDeps) identityKey(cmd *cobra.Command) any {
	if deps.identityInfo == nil {
		return nil
	}
	info, err := deps.identityInfo(cmd.Context())
	switch {
	case apperr.Is(err, apperr.CodeNotInitialized):
		humanPrintf(cmd, "Device keys: no workspace in this folder\n")
		return nil
	case errors.Is(err, fs.ErrNotExist):
		humanPrintf(cmd, "Device keys: none yet for this workspace\n")
		return nil
	case err != nil:
		humanPrintf(cmd, "Device keys: cannot be read: %s\n", apperr.PayloadOf(err).Message)
		return nil
	}
	humanPrintf(cmd, "Device keys: kept in %s\nFingerprint: %s\n", keyStorageText(info.Backend), info.Fingerprint)
	return info.Recipient
}
