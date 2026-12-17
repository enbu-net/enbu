package desktop

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/auth"
	"github.com/enbu-net/enbu/pkg/clock"
)

type AuthStatus struct {
	Authenticated       bool   `json:"authenticated"`
	WorkspaceConfigured bool   `json:"workspace_configured"`
	Username            string `json:"username,omitempty"`
	// GitHubAuthUnknown is set when a local workspace can continue despite
	// an auth lookup failure. It must not be treated as confirmed logout.
	GitHubAuthUnknown bool `json:"github_auth_unknown,omitempty"`
	// Accounts are the signed-in GitHub logins, the most recent sign-in last;
	// Username is the one in use. GITHUB_TOKEN is not among them.
	Accounts []string  `json:"accounts,omitempty"`
	Repo     *RepoInfo `json:"repo,omitempty"`
}

// OAuthStart is a GitHub Device Flow sign-in waiting for the user to enter
// UserCode at VerificationURI.
type OAuthStart struct {
	SessionID       string    `json:"session_id"`
	ExpiresAt       time.Time `json:"expires_at"`
	UserCode        string    `json:"user_code"`
	VerificationURI string    `json:"verification_uri"`
}

// OAuthState is where a GitHub sign-in stands.
type OAuthState string

const (
	OAuthPending OAuthState = "pending"
	OAuthSuccess OAuthState = "success"
	OAuthError   OAuthState = "error"
	OAuthExpired OAuthState = "expired"
	OAuthDenied  OAuthState = "denied"
)

func expiredLogin() apperr.Payload {
	return apperr.PayloadOf(apperr.New(apperr.CodeAuthExpired, "login session expired", nil))
}

type OAuthStatus struct {
	State    OAuthState      `json:"state"`
	Error    *apperr.Payload `json:"error,omitempty"`
	Username string          `json:"username,omitempty"`
}

// GetAuthStatus reports who is signed in. A credential store that cannot be
// read (a locked keyring) is an error, not a signed-out user, unless the
// workspace needs no GitHub account.
func (s *Service) GetAuthStatus() (_ AuthStatus, err error) {
	defer publicInto(&err)
	var status AuthStatus
	s.repoMu.Lock()
	path := s.repoPath
	s.repoMu.Unlock()
	if path != "" {
		if cfg, err := s.app.ForRepository(path).ArtifactLocation(); err == nil {
			status.WorkspaceConfigured = cfg.Storage != "" && !app.UsesGitHubLogin(cfg.Storage)
		}
	}
	if logins, _, err := s.accounts.Accounts(); err == nil {
		status.Accounts = logins
	}
	if s.app.TokenProvider == nil {
		return status, nil
	}
	_, username, err := s.app.TokenProvider()
	if apperr.Is(err, apperr.CodeNotAuthenticated) {
		return status, nil
	}
	if err != nil {
		if status.WorkspaceConfigured {
			status.GitHubAuthUnknown = true
			return status, nil
		}
		return AuthStatus{}, err
	}
	status.Authenticated = true
	status.Username = username
	if repo, err := s.GetRepoStatus(); err == nil && repo.Owner != "" {
		status.Repo = &repo
	}
	s.logger().Debug("GetAuthStatus", "authenticated", status.Authenticated)
	return status, nil
}

func (s *Service) StartOAuthLogin() (_ OAuthStart, err error) {
	defer publicInto(&err)
	s.logger().Info("StartOAuthLogin called")
	sessionID, err := randomSessionID()
	if err != nil {
		return OAuthStart{}, err
	}
	expiresAt := s.clock.Now().Add(10 * time.Minute)
	loginCtx, cancel := clock.WithDeadline(s.context(), s.clock, expiresAt)
	s.replaceOAuthSessions(sessionID, &oauthSession{cancel: cancel, expiresAt: expiresAt, status: OAuthStatus{State: OAuthPending}})

	prompted := make(chan auth.DeviceAuthorization, 1)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		defer cancel()
		s.setOAuthStatus(sessionID, s.runOAuthLogin(loginCtx, sessionID, prompted))
	}()

	select {
	case device := <-prompted:
		return OAuthStart{SessionID: sessionID, ExpiresAt: expiresAt, UserCode: device.UserCode, VerificationURI: device.VerificationURI}, nil
	case <-finished:
		status := s.GetOAuthLoginStatus(sessionID)
		if status.State == OAuthSuccess {
			return OAuthStart{SessionID: sessionID, ExpiresAt: expiresAt}, nil
		}
		if status.Error == nil {
			return OAuthStart{}, errors.New("OAuth login failed")
		}
		return OAuthStart{}, apperr.New(status.Error.Code, status.Error.Message, status.Error.Params)
	case <-s.context().Done():
		cancel()
		return OAuthStart{}, s.context().Err()
	}
}

// replaceOAuthSessions cancels every login under way and keeps only session.
func (s *Service) replaceOAuthSessions(id string, session *oauthSession) {
	s.authMu.Lock()
	defer s.authMu.Unlock()
	for _, old := range s.sessions {
		old.cancel()
	}
	s.sessions = map[string]*oauthSession{id: session}
}

// runOAuthLogin signs in, handing the device code to prompted, and returns
// the status the login ended in.
func (s *Service) runOAuthLogin(ctx context.Context, sessionID string, prompted chan<- auth.DeviceAuthorization) OAuthStatus {
	token, err := s.authLogin(ctx, func(device auth.DeviceAuthorization) error {
		// The code is shown in the app; opening the page is a convenience.
		if s.openURL != nil {
			if err := s.openURL(device.VerificationURI); err != nil {
				s.logger().Warn("could not open the GitHub device page", "err", err)
			}
		}
		prompted <- device
		return nil
	})
	if err != nil {
		s.logger().Error("OAuth login failed", "session_id", sessionID, "err", err)
		return oauthFailure(err)
	}
	return OAuthStatus{State: OAuthSuccess, Username: token.Username}
}

func oauthFailure(err error) OAuthStatus {
	switch {
	case apperr.Is(err, apperr.CodeNetworkUnreachable):
		// GitHub did not answer. A timed-out request also matches
		// context.DeadlineExceeded, but the sign-in has not expired: the
		// person can check the connection and try again.
		payload := apperr.PayloadOf(err)
		return OAuthStatus{State: OAuthError, Error: &payload}
	case (errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled)) && !apperr.Is(err, apperr.CodeIdentityUnavailable):
		payload := expiredLogin()
		return OAuthStatus{State: OAuthExpired, Error: &payload}
	case apperr.Is(err, apperr.CodeAccessDenied):
		payload := apperr.PayloadOf(err)
		return OAuthStatus{State: OAuthDenied, Error: &payload}
	}
	payload := apperr.PayloadOf(err)
	return OAuthStatus{State: OAuthError, Error: &payload}
}

func (s *Service) GetOAuthLoginStatus(sessionID string) OAuthStatus {
	s.authMu.Lock()
	defer s.authMu.Unlock()
	session, ok := s.sessions[sessionID]
	if !ok {
		payload := expiredLogin()
		return OAuthStatus{State: OAuthExpired, Error: &payload}
	}
	if !s.clock.Now().Before(session.expiresAt) && session.status.State == OAuthPending {
		session.cancel()
		payload := expiredLogin()
		session.status = OAuthStatus{State: OAuthExpired, Error: &payload}
	}
	return session.status
}

func (s *Service) CancelOAuthLogin(sessionID string) {
	s.authMu.Lock()
	defer s.authMu.Unlock()
	session, ok := s.sessions[sessionID]
	if !ok {
		return
	}
	session.cancel()
	delete(s.sessions, sessionID)
}

func (s *Service) setOAuthStatus(sessionID string, status OAuthStatus) {
	s.authMu.Lock()
	defer s.authMu.Unlock()
	if session, ok := s.sessions[sessionID]; ok && session.status.State == OAuthPending {
		if !s.clock.Now().Before(session.expiresAt) {
			payload := expiredLogin()
			session.status = OAuthStatus{State: OAuthExpired, Error: &payload}
		} else {
			session.status = status
		}
	}
}

// Logout signs out of the GitHub account named by login. WSL requires the
// name so a retry after an interrupted bridge call cannot delete another
// account. Other platforms accept an empty login for the account in use.
func (s *Service) Logout(login string) error {
	return publicError(s.accounts.Delete(login))
}

func randomSessionID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("generating login session ID: %w", err)
	}
	return hex.EncodeToString(b[:]), nil
}

// accountStore holds the signed-in GitHub accounts; tests replace it.
type accountStore interface {
	Accounts() (logins []string, current string, err error)
	Switch(login string) error
	Delete(login string) error
}

// savedAccounts uses the platform credential store and the account selection
// of the App's data directory, read on every call.
type savedAccounts struct{ app *app.App }

func (a savedAccounts) store() auth.Accounts { return a.app.Accounts }

// Accounts lists none while GITHUB_TOKEN stands in for every saved account.
func (a savedAccounts) Accounts() ([]string, string, error) {
	if a.store().EnvToken() != nil {
		return nil, "", nil
	}
	return a.store().List()
}

func (a savedAccounts) Switch(login string) error {
	_, err := a.store().Switch(login)
	return err
}

func (a savedAccounts) Delete(login string) error { return a.store().Delete(login) }

// SwitchAccount uses another signed-in GitHub account in this data directory.
func (s *Service) SwitchAccount(login string) error {
	return publicError(s.accounts.Switch(login))
}
