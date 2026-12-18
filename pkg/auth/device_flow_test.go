package auth

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/enbu-net/enbu/pkg/clock"

	"github.com/enbu-net/enbu/pkg/apperr"
)

func TestDeviceLoginEndToEnd(t *testing.T) {
	t.Parallel()
	f := stubBackend(t)
	user := func(_ context.Context, token string) (string, int64, error) {
		if token != "github-token" {
			t.Errorf("GitHub token = %q", token)
		}
		return "octo", 123, nil
	}

	var tokenRequests int
	server, httpClient := newHTTPTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("Accept") != "application/json" {
			t.Errorf("Accept = %q", r.Header.Get("Accept"))
		}
		if err := r.ParseForm(); err != nil {
			t.Error(err)
		}
		switch r.URL.Path {
		case "/device/code":
			assertFormValue(t, r.Form, "client_id", "client-id")
			assertFormValue(t, r.Form, "scope", "write:packages")
			_ = json.NewEncoder(w).Encode(deviceCodeResponse{
				DeviceCode:      "device-code",
				UserCode:        "ABCD-1234",
				VerificationURI: githubDeviceURL,
				ExpiresIn:       900,
				Interval:        5,
			})
		case "/access_token":
			tokenRequests++
			assertFormValue(t, r.Form, "client_id", "client-id")
			assertFormValue(t, r.Form, "device_code", "device-code")
			assertFormValue(t, r.Form, "grant_type", deviceGrantType)
			switch tokenRequests {
			case 1:
				_ = json.NewEncoder(w).Encode(deviceTokenResponse{Error: "authorization_pending"})
			case 2:
				_ = json.NewEncoder(w).Encode(deviceTokenResponse{Error: "slow_down", Interval: 12})
			default:
				_ = json.NewEncoder(w).Encode(deviceTokenResponse{
					AccessToken: "github-token",
					TokenType:   "bearer",
					Scope:       "write:packages",
				})
			}
		default:
			t.Errorf("unexpected request path %q", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	var waits []time.Duration
	client := &deviceFlowClient{
		clock:         clock.New(),
		deviceCodeURL: server.URL + "/device/code",
		tokenURL:      server.URL + "/access_token",
		http:          httpClient,
		accounts:      f.accounts,
		user:          user,
		wait: func(_ context.Context, duration time.Duration) error {
			waits = append(waits, duration)
			return nil
		},
	}
	var prompted DeviceAuthorization
	token, err := client.login(context.Background(), "client-id", func(device DeviceAuthorization) error {
		prompted = device
		return nil
	})
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	if prompted.UserCode != "ABCD-1234" || prompted.VerificationURI != githubDeviceURL {
		t.Fatalf("prompt = %#v", prompted)
	}
	if token.Username != "octo" || token.UserID != 123 || token.AccessToken != "github-token" {
		t.Fatalf("stored token = %#v", token)
	}
	if want := []time.Duration{5 * time.Second, 5 * time.Second, 12 * time.Second}; !slices.Equal(waits, want) {
		t.Fatalf("poll waits = %v, want %v", waits, want)
	}
}

func TestDeviceLoginErrors(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		response deviceTokenResponse
		want     error
		wantCode apperr.Code
	}{
		{name: "access denied", response: deviceTokenResponse{Error: "access_denied"}, wantCode: apperr.CodeAccessDenied},
		{name: "expired", response: deviceTokenResponse{Error: "expired_token"}, wantCode: apperr.CodeAuthExpired},
		{name: "expired alias", response: deviceTokenResponse{Error: "token_expired"}, wantCode: apperr.CodeAuthExpired},
		{name: "disabled", response: deviceTokenResponse{Error: "device_flow_disabled"}, want: errors.New("not enabled")},
		{
			name: "unknown",
			response: deviceTokenResponse{
				Error:            "future_error",
				ErrorDescription: "new failure",
			},
			want: errors.New(`"future_error" ("new failure")`),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			serverURL, httpClient := newDeviceFlowServer(t, tt.response)
			client := &deviceFlowClient{
				clock:         clock.New(),
				deviceCodeURL: serverURL + "/device/code",
				tokenURL:      serverURL + "/access_token",
				http:          httpClient,
				wait:          func(context.Context, time.Duration) error { return nil },
			}
			_, err := client.login(context.Background(), "client-id", func(DeviceAuthorization) error {
				return nil
			})
			if tt.wantCode != "" {
				if !apperr.Is(err, tt.wantCode) {
					t.Fatalf("error = %v, want code %q", err, tt.wantCode)
				}
				return
			}
			if err == nil || !contains(err.Error(), tt.want.Error()) {
				t.Fatalf("error = %v, want containing %q", err, tt.want)
			}
		})
	}
}

func TestDeviceLoginReportsExpiredWhenDeviceDeadlineElapses(t *testing.T) {
	t.Parallel()
	serverURL, httpClient := newDeviceFlowServer(t, deviceTokenResponse{})
	client := &deviceFlowClient{
		clock:         clock.New(),
		deviceCodeURL: serverURL + "/device/code",
		tokenURL:      serverURL + "/access_token",
		http:          httpClient,
		wait: func(context.Context, time.Duration) error {
			return context.DeadlineExceeded
		},
	}
	_, err := client.login(context.Background(), "client-id", func(DeviceAuthorization) error { return nil })
	if !apperr.Is(err, apperr.CodeAuthExpired) {
		t.Fatalf("error = %v, want code %q", err, apperr.CodeAuthExpired)
	}
}

func TestDeviceLoginHonorsCancellationBeforePolling(t *testing.T) {
	t.Parallel()
	serverURL, httpClient := newDeviceFlowServer(t, deviceTokenResponse{})
	client := &deviceFlowClient{
		clock:         clock.New(),
		deviceCodeURL: serverURL + "/device/code",
		tokenURL:      serverURL + "/access_token",
		http:          httpClient,
		wait: func(ctx context.Context, _ time.Duration) error {
			<-ctx.Done()
			return ctx.Err()
		},
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := client.login(ctx, "client-id", func(DeviceAuthorization) error { return nil })
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context canceled", err)
	}
}

func newDeviceFlowServer(t *testing.T, tokenResponse deviceTokenResponse) (string, *http.Client) {
	t.Helper()
	return scopedDeviceFlowServer(t, tokenResponse, "write:packages")
}

func scopedDeviceFlowServer(t *testing.T, tokenResponse deviceTokenResponse, scope string) (string, *http.Client) {
	t.Helper()
	server, httpClient := newHTTPTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/device/code":
			if got := r.FormValue("scope"); got != scope {
				t.Errorf("requested scope = %q, want %q", got, scope)
			}
			_ = json.NewEncoder(w).Encode(deviceCodeResponse{
				DeviceCode:      "device-code",
				UserCode:        "ABCD-1234",
				VerificationURI: githubDeviceURL,
				ExpiresIn:       900,
				Interval:        5,
			})
		case "/access_token":
			_ = json.NewEncoder(w).Encode(tokenResponse)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	return server.URL, httpClient
}

func assertFormValue(t *testing.T, values url.Values, key, want string) {
	t.Helper()
	if got := values.Get(key); got != want {
		t.Errorf("%s = %q, want %q", key, got, want)
	}
}

func contains(value, substring string) bool {
	return len(substring) <= len(value) && strings.Contains(value, substring)
}

func TestValidateTokenRequiresBearerAndNormalizedScopes(t *testing.T) {
	t.Parallel()
	valid := deviceTokenResponse{
		AccessToken: "token",
		TokenType:   "BEARER",
		Scope:       "read:packages,write:packages",
	}
	if err := validateToken(valid, deviceScopes); err != nil {
		t.Fatalf("valid token rejected: %v", err)
	}
	extra := valid
	extra.Scope = "repo read:packages write:packages"
	if err := validateToken(extra, deviceScopes); !apperr.Is(err, apperr.CodeAuthExtraScopes) {
		t.Fatalf("extra scope: %v, want %s", err, apperr.CodeAuthExtraScopes)
	}
	for _, mutate := range []func(*deviceTokenResponse){
		func(token *deviceTokenResponse) { token.AccessToken = "" },
		func(token *deviceTokenResponse) { token.TokenType = "mac" },
		func(token *deviceTokenResponse) { token.Scope = "repo read:packages" },
		func(token *deviceTokenResponse) { token.Scope = "write:packages delete:packages" },
		func(token *deviceTokenResponse) { token.Scope = "delete:packages" },
		func(token *deviceTokenResponse) { token.Scope = "repo read:org write:packages" },
	} {
		token := valid
		mutate(&token)
		if err := validateToken(token, deviceScopes); err == nil {
			t.Fatalf("invalid token accepted: %#v", token)
		}
	}
}

func TestPruneAuthorizationIsLazyAccountBoundAndNotSaved(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		userID   int64
		scope    string
		wantOK   bool
		wantCode apperr.Code
	}{
		{"same account", 123, "delete:packages,read:packages", true, ""},
		{"read implied by write", 123, "delete:packages,write:packages", true, ""},
		{"unexpected unrelated permission", 123, "read:packages,delete:packages,repo", false, apperr.CodeAuthExtraScopes},
		{"other account selected", 456, "delete:packages,read:packages", false, apperr.CodeAuthPruneAccount},
		{"read only", 123, "read:packages", false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := stubBackend(t)
			saved := testAccount(123)
			if err := f.saveToken(saved); err != nil {
				t.Fatal(err)
			}
			serverURL, httpClient := scopedDeviceFlowServer(t, deviceTokenResponse{
				AccessToken: "prune-fixture", TokenType: "bearer", Scope: tc.scope,
			}, "read:packages delete:packages")
			client := &deviceFlowClient{
				clock: clock.New(), accounts: f.accounts, http: httpClient,
				deviceCodeURL: serverURL + "/device/code", tokenURL: serverURL + "/access_token",
				wait: func(context.Context, time.Duration) error { return nil },
				user: func(context.Context, string) (string, int64, error) { return "octo", tc.userID, nil },
			}
			prompts := 0
			token := client.pruneToken(t.Context(), func(DeviceAuthorization) error {
				prompts++
				return nil
			})
			if prompts != 0 {
				t.Fatal("prompted before obtaining the prune credential")
			}
			for range 2 {
				got, err := token()
				if tc.wantOK && (err != nil || got != "prune-fixture") {
					t.Fatalf("prune authorization: %v", err)
				}
				if !tc.wantOK && (err == nil || got != "") {
					t.Fatal("expected no prune credential")
				}
				if tc.wantCode != "" && !apperr.Is(err, tc.wantCode) {
					t.Fatalf("prune authorization: %v, want %s", err, tc.wantCode)
				}
				if tc.wantCode == apperr.CodeAuthPruneAccount {
					var appErr *apperr.Error
					if !errors.As(err, &appErr) || appErr.Params()["account"] != "octo" {
						t.Fatalf("account param missing from %v", err)
					}
				}
			}
			if prompts != 1 {
				t.Fatalf("prompts = %d, want one per invocation", prompts)
			}
			if got, err := f.loadToken(); err != nil || *got != *saved {
				t.Fatalf("saved account changed: %v", err)
			}
		})
	}
}

func TestPruneHonorsExplicitEnvironmentCredential(t *testing.T) {
	t.Parallel()
	f := stubBackend(t)
	f.env["GITHUB_TOKEN"] = "environment-fixture"
	token := Client{Accounts: f.accounts}.PruneToken(t.Context(), nil)
	if got, err := token(); err != nil || got != f.env["GITHUB_TOKEN"] {
		t.Fatalf("explicit credential not used: %v", err)
	}
}

func TestDecodeJSONRejectsOversizeAndUnknownFields(t *testing.T) {
	t.Parallel()
	for _, body := range []string{
		`{"access_token":"token","token_type":"bearer","scope":"repo","extra":true}`,
		`{"value":"` + strings.Repeat("x", maxResponseBytes) + `"}`,
	} {
		response := &http.Response{
			Header: http.Header{"Content-Type": []string{"application/json"}},
			Body:   io.NopCloser(strings.NewReader(body)),
		}
		var result deviceTokenResponse
		if err := decodeJSON(response, &result); err == nil {
			t.Fatalf("decodeJSON accepted invalid body")
		}
	}
}

func TestClientIDDefaultsToEnbuAndHonorsOverride(t *testing.T) {
	t.Parallel()
	if got := clientID(func(string) string { return "" }); got != defaultClientID {
		t.Fatalf("default client ID = %q", got)
	}
	env := map[string]string{"ENBU_CLIENT_ID": "custom-client-id"}
	if got := clientID(func(k string) string { return env[k] }); got != "custom-client-id" {
		t.Fatalf("overridden client ID = %q", got)
	}
}

// A GitHub that cannot be reached must say so, so the sign-in screen can ask
// the person to check the connection instead of showing an unexpected error.
func TestDeviceLoginReportsUnreachableGitHub(t *testing.T) {
	t.Parallel()
	unreachable := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}
	})}
	client := &deviceFlowClient{
		clock:         clock.New(),
		deviceCodeURL: "https://github.invalid/login/device/code",
		tokenURL:      "https://github.invalid/login/oauth/access_token",
		http:          unreachable,
	}
	_, err := client.login(t.Context(), "client-id", func(DeviceAuthorization) error { return nil })
	if !apperr.Is(err, apperr.CodeNetworkUnreachable) {
		t.Fatalf("error = %v, want code %q", err, apperr.CodeNetworkUnreachable)
	}
}

// A sign-in the person cancelled stays a cancellation, not a network failure.
func TestDeviceLoginCancelledRequestIsNotUnreachable(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	client := &deviceFlowClient{
		clock:         clock.New(),
		deviceCodeURL: "https://github.invalid/login/device/code",
		tokenURL:      "https://github.invalid/login/oauth/access_token",
		http: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			cancel()
			return nil, context.Canceled
		})},
	}
	_, err := client.login(ctx, "client-id", func(DeviceAuthorization) error { return nil })
	if !errors.Is(err, context.Canceled) || apperr.Is(err, apperr.CodeNetworkUnreachable) {
		t.Fatalf("error = %v, want a cancellation", err)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
