package cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/app/apptest"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/auth"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/jonboulle/clockwork"
	"github.com/opencontainers/go-digest"
)

func noLogin(t *testing.T) joinDeps {
	return joinDeps{
		authLoginDeps: authLoginDeps{
			login: func(context.Context, auth.DevicePrompter) (*auth.StoredToken, error) {
				t.Error("join signed in although the workspace is not on GHCR")
				return nil, errors.New("unexpected sign-in")
			},
			openBrowser: func(string) error { return nil },
		},
		signedIn: func() bool { return false },
	}
}

// A device with nothing but the invite code joins, shows its fingerprint,
// waits, and finishes once the admin approves it.
func TestJoinWaitsForApproval(t *testing.T) {
	t.Parallel()
	alice := newFounder(t)
	code, err := alice.InviteCode()
	if err != nil {
		t.Fatal(err)
	}
	fake := clockwork.NewFakeClock()
	flaky := &flakyStore{Store: alice.Storage}
	bob := &app.App{Storage: flaky, TokenProvider: &deleteTestTokenProvider{}, RepoDetector: &deleteTestRepoDetector{},
		Identities: &apptest.Identities{}, RepositoryDir: t.TempDir(), DataDir: t.TempDir(), Runtime: &app.Runtime{Clock: fake}}

	cmd := newJoinCommandWithDeps(bob, noLogin(t))
	var stdout, stderr bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs([]string{code, "--name", "bob"})
	done := make(chan error, 1)
	go func() { done <- cmd.ExecuteContext(t.Context()) }()

	// Approve once the request is there, then let the wait look again.
	var requests []app.JoinRequestInfo
	for deadline := time.Now().Add(10 * time.Second); len(requests) == 0; {
		if time.Now().After(deadline) {
			t.Fatal("no join request appeared")
		}
		requests, err = alice.ListJoinRequests(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if requests[0].Name != "bob" {
		t.Fatalf("request = %+v", requests[0])
	}
	if err := alice.ApproveMember(context.Background(), requests[0].DeviceID, ""); err != nil {
		t.Fatal(err)
	}
	// One dropped connection while waiting must not end the wait.
	flaky.failures.Store(1)
	// Advance the clock whenever the wait sleeps, and watch for the end of
	// the command at the same time: after approval no timer comes again.
	go func() {
		for t.Context().Err() == nil {
			if fake.BlockUntilContext(t.Context(), 1) == nil {
				fake.Advance(app.ApprovalPollInterval)
			}
		}
	}()
	for deadline := time.After(30 * time.Second); ; {
		select {
		case <-deadline:
			t.Fatal("join did not finish after approval")
		case err := <-done:
			if err != nil {
				t.Fatalf("join: %v\n%s", err, stderr.String())
			}
			if !strings.Contains(stderr.String(), requests[0].Fingerprint) {
				t.Fatalf("join did not show the fingerprint:\n%s", stderr.String())
			}
			if !strings.Contains(stdout.String(), "Approved") {
				t.Fatalf("stdout = %q", stdout.String())
			}
			if _, err := os.Stat(filepath.Join(bob.RepositoryDir, "enbu.toml")); err != nil {
				t.Fatal(err)
			}
			return
		}
	}
}

// join never founds a workspace: without a trust root there is nothing to
// join, and founding one would split the team.
func TestJoinNeedsAWorkspaceToJoin(t *testing.T) {
	t.Parallel()
	a := &app.App{Identities: &apptest.Identities{}, RepositoryDir: t.TempDir(), DataDir: t.TempDir()}
	cmd := newJoinCommandWithDeps(a, noLogin(t))
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs(nil)
	if err := cmd.Execute(); !apperr.Is(err, apperr.CodeConfigNotFound) {
		t.Fatalf("without enbu.toml: %v", err)
	}
	cfg := config.NewProject()
	cfg.Storage = "oci://registry.example/team/app"
	if err := config.SaveProjectTo(a.RepositoryDir, cfg); err != nil {
		t.Fatal(err)
	}
	cmd = newJoinCommandWithDeps(a, noLogin(t))
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs(nil)
	if err := cmd.Execute(); !apperr.Is(err, apperr.CodeNotInitialized) {
		t.Fatalf("without control_genesis: %v", err)
	}
}

// A GHCR workspace needs a GitHub account before the join request can be
// written, so join signs in first instead of failing.
func TestJoinSignsInForGHCR(t *testing.T) {
	t.Parallel()
	a := &app.App{Identities: &apptest.Identities{}, RepositoryDir: t.TempDir(), DataDir: t.TempDir()}
	cfg := config.NewProject()
	cfg.Storage = "oci://ghcr.io/team/app-enbu"
	cfg.ControlGenesis = "sha256:" + strings.Repeat("0", 64)
	if err := config.SaveProjectTo(a.RepositoryDir, cfg); err != nil {
		t.Fatal(err)
	}
	stop := errors.New("stop after sign-in")
	called := false
	deps := joinDeps{
		authLoginDeps: authLoginDeps{
			login: func(context.Context, auth.DevicePrompter) (*auth.StoredToken, error) {
				called = true
				return nil, stop
			},
			openBrowser: func(string) error { return nil },
		},
		signedIn: func() bool { return false },
	}
	cmd := newJoinCommandWithDeps(a, deps)
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs(nil)
	if err := cmd.Execute(); !errors.Is(err, stop) || !called {
		t.Fatalf("join = %v, signed in %v", err, called)
	}
}

// flakyStore fails the next failures discoveries the way a dropped
// connection does: with an error no code classifies.
type flakyStore struct {
	storage.Store
	failures atomic.Int32
}

func (f *flakyStore) Discover(ctx context.Context, kind storage.Kind, scope string) ([]digest.Digest, error) {
	if f.failures.Add(-1) >= 0 {
		return nil, errors.New("connection reset by peer")
	}
	f.failures.Store(0)
	return f.Store.Discover(ctx, kind, scope)
}

// A device that is already a member finishes at once, and --json says so.
func TestJoinWhenAlreadyAMember(t *testing.T) {
	t.Parallel()
	alice := newFounder(t)
	for _, args := range [][]string{nil, {"--json"}} {
		cmd := newJoinCommandWithDeps(alice, noLogin(t))
		cmd.PersistentFlags().Bool("json", false, "") // the root command's flag
		var stdout bytes.Buffer
		cmd.SetOut(&stdout)
		cmd.SetErr(&bytes.Buffer{})
		cmd.SetArgs(args)
		if err := cmd.ExecuteContext(t.Context()); err != nil {
			t.Fatalf("join %v: %v", args, err)
		}
		if args == nil && !strings.Contains(stdout.String(), "already a member") {
			t.Fatalf("stdout = %q", stdout.String())
		}
		if args != nil && !strings.Contains(stdout.String(), `"approved":true`) {
			t.Fatalf("json = %q", stdout.String())
		}
	}
}

// A device already signed in to GitHub does not sign in again on every join.
func TestJoinDoesNotSignInAgain(t *testing.T) {
	t.Parallel()
	alice := newFounder(t)
	a := &app.App{Storage: alice.Storage, Identities: &apptest.Identities{}, RepositoryDir: t.TempDir(), DataDir: t.TempDir()}
	cfg := config.NewProject()
	cfg.Storage = "oci://GHCR.io/team/app-enbu"
	cfg.ControlGenesis = "sha256:" + strings.Repeat("0", 64)
	if err := config.SaveProjectTo(a.RepositoryDir, cfg); err != nil {
		t.Fatal(err)
	}
	deps := noLogin(t)
	deps.signedIn = func() bool { return true }
	cmd := newJoinCommandWithDeps(a, deps)
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs(nil)
	_ = cmd.ExecuteContext(t.Context()) // fails later on the made-up genesis
}
