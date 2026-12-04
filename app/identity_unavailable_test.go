package app

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/enbu-net/enbu/app/apptest"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/identity"
	"github.com/enbu-net/enbu/pkg/keystore"
)

type noIdentityBackend struct {
	*apptest.Identities
	reason string
}

func (n *noIdentityBackend) Create(context.Context, string) (*identity.Device, identity.PublicInfo, string, error) {
	return nil, identity.PublicInfo{}, "", &identity.UnavailableError{Reason: n.reason}
}

// init says why no identity could be made, with the same reason doctor shows,
// instead of an internal error.
func TestInitReportsAnUnusableIdentityBackend(t *testing.T) {
	t.Parallel()
	for name, store := range unusableBackends() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			a := &App{Storage: newMemRegistry(), TokenProvider: &staticTokenProvider{token: "tok", username: "alice"},
				RepoDetector: &staticRepoDetector{owner: "o", repo: "r"}, Identities: store, DataDir: t.TempDir()}
			prepareApp(t, a, "default")
			_, err := a.InitializeRepository(bg, InitOptions{})
			if !apperr.Is(err, apperr.CodeIdentityUnavailable) {
				t.Fatalf("code = %v, want identity_unavailable", err)
			}
			var appErr *apperr.Error
			if !errors.As(err, &appErr) || appErr.Params()["reason"] == "" {
				t.Fatalf("no reason for the user: %v", err)
			}
			if !errors.Is(err, identity.ErrUnavailable) {
				t.Fatalf("cause lost: %v", err)
			}
		})
	}
}

// unusableBackends are the stores that cannot create a key, by what fails.
func unusableBackends() map[string]IdentityStore {
	return map[string]IdentityStore{
		"hardware": &noIdentityBackend{Identities: &apptest.Identities{}, reason: "hardware identity unavailable: open /dev/tpmrm0: permission denied"},
		"keyring":  &noIdentityBackend{Identities: &apptest.Identities{}, reason: "OS keyring unavailable: timed out"},
	}
}

// requireIdentityUnavailable checks that err tells the user why, keeping the cause.
func requireIdentityUnavailable(t *testing.T, err error, reason string) {
	t.Helper()
	if !apperr.Is(err, apperr.CodeIdentityUnavailable) {
		t.Fatalf("code = %v, want identity_unavailable", err)
	}
	var appErr *apperr.Error
	if !errors.As(err, &appErr) || appErr.Params()["reason"] != reason {
		t.Fatalf("reason = %q, want %q (%v)", appErr.Params()["reason"], reason, err)
	}
	if !errors.Is(err, identity.ErrUnavailable) {
		t.Fatalf("cause lost: %v", err)
	}
}

// 'enbu identity create' reports an unusable backend the same way init does.
func TestCreateIdentityReportsAnUnusableIdentityBackend(t *testing.T) {
	t.Parallel()
	reasons := map[string]string{
		"hardware": "hardware identity unavailable: open /dev/tpmrm0: permission denied",
		"keyring":  "OS keyring unavailable: timed out",
	}
	for name, store := range unusableBackends() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			a := &App{DataDir: t.TempDir(), Identities: store}
			prepareApp(t, a, "default")
			_, _, err := a.CreateIdentity(context.Background())
			requireIdentityUnavailable(t, err, reasons[name])
		})
	}
}

type lostBackend struct{ *apptest.Identities }

func (lostBackend) Load(context.Context, string) (*identity.Device, error) {
	return nil, &identity.UnavailableError{Reason: "keyring unavailable", Err: fmt.Errorf("dbus: no reply")}
}

func (lostBackend) Info(context.Context, string) (identity.PublicInfo, error) {
	return identity.PublicInfo{}, &identity.UnavailableError{Reason: "keyring unavailable"}
}

// A device whose saved keys can no longer be reached says so on every
// operation, not only init, and the reason does not repeat the sentinel.
func TestLoadingAnUnreachableIdentityReportsWhy(t *testing.T) {
	t.Parallel()
	keys := &apptest.Identities{}
	a := &App{Storage: newMemRegistry(), TokenProvider: &staticTokenProvider{token: "tok", username: "alice"},
		RepoDetector: &staticRepoDetector{owner: "o", repo: "r"}, Identities: keys, DataDir: t.TempDir()}
	prepareApp(t, a, "default")
	if _, err := a.InitializeRepository(bg, InitOptions{}); err != nil {
		t.Fatal(err)
	}
	a.Identities = lostBackend{keys}
	_, err := a.openSession(bg)
	requireIdentityUnavailable(t, err, "keyring unavailable")
	_, err = a.IdentityInfo(context.Background())
	requireIdentityUnavailable(t, err, "keyring unavailable")
}

// A locked OS keyring gets its own code, so the GUI asks the person to unlock
// it instead of pointing at doctor for a missing backend.
func TestLockedKeyringHasItsOwnCode(t *testing.T) {
	t.Parallel()
	cause := fmt.Errorf("%w: unlock it", keystore.ErrLocked)
	err := identityError(&identity.UnavailableError{Reason: cause.Error(), Err: cause})
	if !apperr.Is(err, apperr.CodeKeyringLocked) {
		t.Fatalf("code = %v", apperr.CodeOf(err))
	}
	if err := identityError(&identity.UnavailableError{Reason: "no keyring"}); !apperr.Is(err, apperr.CodeIdentityUnavailable) {
		t.Fatalf("code = %v", apperr.CodeOf(err))
	}
}

// The identity_backend check follows ENBU_IDENTITY_BACKEND: keyring mode is
// judged by the keyring alone, hardware mode by the hardware alone.
func TestDoctorIdentityBackendFollowsTheMode(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		d      identity.Diagnosis
		status CheckStatus
	}{
		"keyring mode with hardware and a locked keyring": {identity.Diagnosis{Mode: "keyring", Available: true, KeyringLocked: true}, "warn"},
		"hardware mode without hardware":                  {identity.Diagnosis{Mode: "hardware", FallbackAvailable: true}, "warn"},
		"keyring mode with a denied TPM":                  {identity.Diagnosis{Mode: "keyring", Denied: true, FallbackAvailable: true}, "ok"},
		"auto without hardware":                           {identity.Diagnosis{Mode: "auto", FallbackAvailable: true}, "ok"},
		"a mode that is not one":                          {identity.Diagnosis{ModeError: "invalid ENBU_IDENTITY_BACKEND", Available: true, FallbackAvailable: true}, "fail"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r := DoctorReport{Diagnosis: tc.d, Healthy: true}
			r.addIdentityBackend()
			if got := r.Checks[0].Status; got != tc.status {
				t.Fatalf("status = %s (%s), want %s", got, r.Checks[0].Message, tc.status)
			}
		})
	}
}
