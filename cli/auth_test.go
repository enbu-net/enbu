package cli

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/auth"
	"github.com/enbu-net/enbu/pkg/winbridge"
)

func deviceLogin(t *testing.T) func(context.Context, auth.DevicePrompter) (*auth.StoredToken, error) {
	t.Helper()
	return func(_ context.Context, prompt auth.DevicePrompter) (*auth.StoredToken, error) {
		if err := prompt(auth.DeviceAuthorization{UserCode: "ABCD-1234", VerificationURI: "https://github.com/login/device"}); err != nil {
			t.Fatal(err)
		}
		return &auth.StoredToken{Username: "octo"}, nil
	}
}

func TestAuthLoginShowsTheDeviceCode(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{{"login"}, {"login", "--json"}} {
		var opened string
		cmd := jsonTestRoot(newAuthLoginCommandWithDeps(authLoginDeps{login: deviceLogin(t), openBrowser: func(uri string) error { opened = uri; return nil }}))
		var stdout, stderr bytes.Buffer
		cmd.SetOut(&stdout)
		cmd.SetErr(&stderr)
		cmd.SetArgs(args)
		if err := cmd.ExecuteContext(context.Background()); err != nil {
			t.Fatalf("ExecuteContext: %v", err)
		}
		if opened != "https://github.com/login/device" {
			t.Fatalf("opened URL = %q", opened)
		}
		if !strings.Contains(stderr.String(), "Enter the code ABCD-1234 at https://github.com/login/device") {
			t.Fatalf("stderr = %q", stderr.String())
		}
		if !strings.Contains(stdout.String(), "octo") {
			t.Fatalf("stdout = %q", stdout.String())
		}
	}
}

func TestAuthLoginOpenFailureUsesManualMessage(t *testing.T) {
	t.Parallel()
	cmd := newAuthLoginCommandWithDeps(authLoginDeps{login: deviceLogin(t), openBrowser: func(string) error { return errors.New("headless") }})
	var output bytes.Buffer
	cmd.SetOut(&output)
	cmd.SetErr(&output)
	if err := cmd.ExecuteContext(context.Background()); err != nil {
		t.Fatalf("ExecuteContext: %v", err)
	}
	if !strings.Contains(output.String(), "Could not open the browser automatically") {
		t.Fatalf("output = %q", output.String())
	}
}

func TestAuthSwitchUsesTheNamedAccount(t *testing.T) {
	t.Parallel()
	var asked string
	cmd := newAuthSwitchCommandWithDeps(func(login string) (*auth.StoredToken, error) {
		asked = login
		return &auth.StoredToken{Username: "octo-work"}, nil
	})
	var output bytes.Buffer
	cmd.SetOut(&output)
	cmd.SetArgs([]string{"octo-work"})
	if err := cmd.ExecuteContext(context.Background()); err != nil {
		t.Fatalf("ExecuteContext: %v", err)
	}
	if asked != "octo-work" || !strings.Contains(output.String(), "Using GitHub account: octo-work") {
		t.Fatalf("switched to %q, output %q", asked, output.String())
	}

	cmd = newAuthSwitchCommandWithDeps(func(string) (*auth.StoredToken, error) {
		t.Fatal("switch without a login should not reach the store")
		return nil, nil
	})
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs(nil)
	if err := cmd.ExecuteContext(context.Background()); err == nil {
		t.Fatal("switch without a login succeeded")
	}
}

func TestWSLLogoutRequiresAnAccountAsInvalidArgument(t *testing.T) { //nolint:paralleltest // replaces winbridge.InWSL
	original := winbridge.InWSL
	t.Cleanup(func() { winbridge.InWSL = original })
	winbridge.InWSL = func() bool { return true }
	cmd := newAuthLogoutCommand(&app.App{DataDir: t.TempDir()})
	cmd.SetArgs([]string{})
	if err := cmd.Execute(); !apperr.Is(err, apperr.CodeInvalidArgument) {
		t.Fatalf("logout without --user: %v", err)
	}
}

func TestAuthLogoutUserSignsOutOfThatAccount(t *testing.T) {
	t.Parallel()
	var removed string
	cmd := newAuthLogoutCommandWithDelete(func(login string) error {
		removed = login
		return nil
	})
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetArgs([]string{"--user", "octo-work"})
	if err := cmd.ExecuteContext(context.Background()); err != nil {
		t.Fatalf("ExecuteContext: %v", err)
	}
	if removed != "octo-work" {
		t.Fatalf("signed out of %q, want octo-work", removed)
	}
}

func TestAuthLoginUsesEnvironmentWithoutDeviceFlow(t *testing.T) {
	t.Parallel()
	env := map[string]string{"GITHUB_TOKEN": "ephemeral-test-token", "GITHUB_ACTOR": "ci-test-user"}
	accounts := auth.Accounts{DataDir: t.TempDir(), Store: &auth.CredentialStore{Getenv: func(k string) string { return env[k] }}}
	cmd := newAuthLoginCommandWithDeps(authLoginDeps{envToken: accounts.EnvToken})
	var output bytes.Buffer
	cmd.SetOut(&output)
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), "ci-test-user") || strings.Contains(output.String(), "ephemeral-test-token") {
		t.Fatalf("unexpected login output: %q", output.String())
	}
}

func TestAuthResetRequiresConfirmation(t *testing.T) {
	t.Parallel()
	cmd := newAuthResetCommand(func() error { return nil })
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "--yes") {
		t.Fatalf("reset without confirmation = %v", err)
	}
}
