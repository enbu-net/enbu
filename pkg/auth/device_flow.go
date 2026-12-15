package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	gh "github.com/enbu-net/enbu/pkg/provider/github"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/clock"
	"github.com/enbu-net/enbu/pkg/winbridge"
)

const (
	deviceGrantType = "urn:ietf:params:oauth:grant-type:device_code"
	// Sign-in precedes workspace creation and membership. Neither needs
	// package deletion. write:packages includes pulling on GHCR.
	packageReadScope   = "read:packages"
	packageWriteScope  = "write:packages"
	packageDeleteScope = "delete:packages"
	deviceScopes       = packageWriteScope
	pruneScopes        = packageReadScope + " " + packageDeleteScope
	maxDeviceValueSize = 2048
	maxResponseBytes   = 4 * 1024
	// defaultClientID is enbu's public GitHub OAuth app; ENBU_CLIENT_ID
	// overrides it.
	defaultClientID = "Ov23li6nFmfdF4FW9ikd"
)

const (
	githubDeviceCodeURL = "https://github.com/login/device/code"
	githubTokenURL      = "https://github.com/login/oauth/access_token" //nolint:gosec // public OAuth endpoints, not credentials.
	githubDeviceURL     = "https://github.com/login/device"
)

type DeviceAuthorization struct {
	UserCode        string
	VerificationURI string
}

type DevicePrompter func(DeviceAuthorization) error

// Client signs in to GitHub with the Device Flow: the user enters a code at
// github.com/login/device, so no callback server or broker is involved.
type Client struct {
	Clock clock.Clock
	// Accounts keeps the account a sign-in adds.
	Accounts Accounts
}

// gitHubUser is the login and user ID token belongs to.
func gitHubUser(ctx context.Context, token string) (string, int64, error) {
	user, err := gh.NewClient(token).GetUser(ctx)
	if err != nil {
		return "", 0, err
	}
	return user.Login, user.ID, nil
}

type deviceFlowClient struct {
	clock         clock.Clock
	deviceCodeURL string
	tokenURL      string
	http          *http.Client
	wait          func(context.Context, time.Duration) error
	// user is the login and user ID a token belongs to (gitHubUser).
	user     func(ctx context.Context, token string) (string, int64, error)
	accounts Accounts
	// Nonzero only for a separate, unsaved Packages authorization.
	pruneUserID int64
}

type deviceCodeResponse struct {
	DeviceCode      string `json:"device_code"`
	UserCode        string `json:"user_code"`
	VerificationURI string `json:"verification_uri"`
	ExpiresIn       int    `json:"expires_in"`
	Interval        int    `json:"interval"`
}

type deviceTokenResponse struct {
	AccessToken      string `json:"access_token"`
	TokenType        string `json:"token_type"`
	Scope            string `json:"scope"`
	Error            string `json:"error"`
	ErrorDescription string `json:"error_description"`
	ErrorURI         string `json:"error_uri"`
	Interval         int    `json:"interval"`
}

// Login shows prompt the code to enter, waits for the user to authorize it and
// saves the token.
func (c Client) Login(ctx context.Context, prompt DevicePrompter) (*StoredToken, error) {
	if token := c.Accounts.store().envToken(); token != nil {
		return token, nil
	}
	if c.Accounts.store().Bridge {
		if err := winbridge.Shared().CheckProtocol(ctx); err != nil {
			return nil, bridgeAuthError(err)
		}
	}
	return c.deviceFlow().login(ctx, clientID(c.Accounts.store().getenv), prompt)
}

func (c Client) deviceFlow() *deviceFlowClient {
	if c.Clock == nil {
		c.Clock = clock.New()
	}
	return &deviceFlowClient{
		clock:         c.Clock,
		deviceCodeURL: githubDeviceCodeURL,
		tokenURL:      githubTokenURL,
		http:          newHTTPClient(),
		wait:          func(ctx context.Context, d time.Duration) error { return clock.Wait(ctx, c.Clock, d) },
		user:          gitHubUser,
		accounts:      c.Accounts,
	}
}

// PruneToken supplies the GitHub Packages credential for one history prune.
// Authorization starts after the repository has verified the plan, checked
// for targets that remain, and verified the current device's right to prune. An explicitly
// supplied GITHUB_TOKEN stays under the caller's control as for sign-in.
func (c Client) PruneToken(ctx context.Context, prompt DevicePrompter) func() (string, error) {
	return c.deviceFlow().pruneToken(ctx, prompt)
}

func (c *deviceFlowClient) pruneToken(ctx context.Context, prompt DevicePrompter) func() (string, error) {
	return sync.OnceValues(func() (string, error) {
		if token := c.accounts.EnvToken(); token != nil {
			return token.AccessToken, nil
		}
		active, err := c.accounts.Load()
		if err != nil {
			return "", err
		}
		if active.UserID <= 0 {
			return "", notLoggedInError()
		}
		flow := *c
		flow.pruneUserID = active.UserID
		token, err := flow.login(ctx, clientID(c.accounts.store().getenv), prompt)
		if err != nil {
			return "", err
		}
		current, err := c.accounts.Load()
		if err != nil {
			return "", err
		}
		if current.UserID != active.UserID {
			return "", apperr.New(apperr.CodeAccessDenied, "the active GitHub account changed during prune authorization", nil)
		}
		return token.AccessToken, nil
	})
}

func (c *deviceFlowClient) scopes() string {
	if c.pruneUserID != 0 {
		return pruneScopes
	}
	return deviceScopes
}

func (c *deviceFlowClient) login(
	parent context.Context,
	clientID string,
	prompt DevicePrompter,
) (*StoredToken, error) {
	if clientID == "" || len(clientID) > 256 {
		return nil, errors.New("invalid GitHub OAuth client ID")
	}
	if prompt == nil {
		return nil, errors.New("device authorization prompt is unavailable")
	}

	device, err := c.requestDeviceCode(parent, clientID)
	if err != nil {
		return nil, err
	}
	if err := prompt(DeviceAuthorization{
		UserCode:        device.UserCode,
		VerificationURI: device.VerificationURI,
	}); err != nil {
		return nil, fmt.Errorf("showing device authorization: %w", err)
	}

	expiresAt := c.clock.Now().Add(time.Duration(device.ExpiresIn) * time.Second)
	ctx, cancel := clock.WithDeadline(parent, c.clock, expiresAt)
	defer cancel()
	accessToken, err := c.poll(ctx, parent, clientID, device.DeviceCode, time.Duration(device.Interval)*time.Second, expiresAt)
	if err != nil {
		return nil, err
	}
	return c.finishDeviceLogin(ctx, accessToken)
}

// poll asks for the token every interval, as long as GitHub says to, until
// the person approves the code, refuses it, or it expires at expiresAt.
func (c *deviceFlowClient) poll(ctx, parent context.Context, clientID, deviceCode string, interval time.Duration, expiresAt time.Time) (string, error) {
	for {
		if err := c.wait(ctx, interval); err != nil {
			if errors.Is(err, context.DeadlineExceeded) && parent.Err() == nil {
				return "", apperr.New(apperr.CodeAuthExpired, msgDeviceCodeExpired, nil)
			}
			return "", fmt.Errorf("waiting for device authorization: %w", err)
		}
		if !c.clock.Now().Before(expiresAt) && parent.Err() == nil {
			return "", apperr.New(apperr.CodeAuthExpired, msgDeviceCodeExpired, nil)
		}
		response, err := c.requestToken(ctx, clientID, deviceCode)
		if err != nil {
			return "", err
		}
		if response.Error == "" {
			if err := validateToken(*response, c.scopes()); err != nil {
				return "", fmt.Errorf("validating device token: %w", err)
			}
			return response.AccessToken, nil
		}
		if interval, err = nextPoll(response, interval); err != nil {
			return "", err
		}
	}
}

// nextPoll reads a refusal of the token request: the interval to ask again
// after, or the error that ends the login.
func nextPoll(response *deviceTokenResponse, interval time.Duration) (time.Duration, error) {
	switch response.Error {
	case "authorization_pending":
		return interval, nil
	case "slow_down":
		interval += 5 * time.Second
		if server := time.Duration(response.Interval) * time.Second; server > interval && server <= 5*time.Minute {
			interval = server
		}
		return interval, nil
	case "expired_token", "token_expired":
		return 0, apperr.New(apperr.CodeAuthExpired, msgDeviceCodeExpired, nil)
	case "access_denied":
		return 0, apperr.New(apperr.CodeAccessDenied, "access denied by user", nil)
	case "device_flow_disabled":
		return 0, errors.New("GitHub Device Flow is not enabled for this OAuth app")
	case "incorrect_client_credentials":
		return 0, errors.New("invalid GitHub OAuth client ID")
	case "incorrect_device_code":
		return 0, errors.New("invalid GitHub device code")
	case "unsupported_grant_type":
		return 0, errors.New("GitHub rejected the Device Flow grant type")
	default:
		return 0, fmt.Errorf("device authorization failed: %q (%q)", response.Error, response.ErrorDescription)
	}
}

// clientID is the GitHub OAuth app to sign in with: ENBU_CLIENT_ID, or enbu's.
func clientID(getenv func(string) string) string {
	if id := getenv("ENBU_CLIENT_ID"); id != "" {
		return id
	}
	return defaultClientID
}
