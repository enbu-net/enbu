package app

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/enbu-net/enbu/app/apptest"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
	"github.com/opencontainers/go-digest"
	"oras.land/oras-go/v2/registry/remote/errcode"
)

// GHCR answers 403 to a GitHub account the package was not shared with. A
// teammate joining from an invite code must learn whom to ask, not just that
// access was denied.
func TestJoiningAPrivateGHCRPackageSaysWhomToAsk(t *testing.T) {
	t.Parallel()
	alice := newEmptyAlice(t)
	code, err := alice.InviteCode()
	if err != nil {
		t.Fatal(err)
	}
	bob := newDevice(t, alice)
	if err := os.Remove(filepath.Join(bob.RepositoryDir, "enbu.toml")); err != nil {
		t.Fatal(err)
	}
	if err := bob.AcceptInvite(bg, code); err != nil {
		t.Fatal(err)
	}
	refused := &errcode.ErrorResponse{Method: http.MethodGet, StatusCode: http.StatusForbidden}
	// The fixture storage stands in for ghcr.io/team/app-enbu.
	cfg, err := bob.loadProject()
	if err != nil {
		t.Fatal(err)
	}
	cfg.Storage = "oci://ghcr.io/team/app-enbu"
	if err := bob.saveProject(cfg); err != nil {
		t.Fatal(err)
	}
	bob.Storage = storagetest.Wrap(bob.Storage, storagetest.Hooks{
		Publish: func(context.Context, storage.Store, storage.Object) error { return refused },
		FetchHead: func(context.Context, storage.Store, storage.Kind, string, digest.Digest) ([]byte, error) {
			return nil, refused
		},
		OpenPayload: func(context.Context, storage.Store, storage.Kind, string, digest.Digest) (io.ReadCloser, error) {
			return nil, refused
		},
		Discover: func(context.Context, storage.Store, storage.Kind, string) ([]digest.Digest, error) {
			return nil, refused
		},
	})
	_, err = bob.InitializeRepository(bg, InitOptions{})
	payload := apperr.PayloadOf(err)
	if payload.Code != apperr.CodeGHCRAccessDenied || payload.Params["owner"] != "team" || payload.Params["package"] != "app-enbu" {
		t.Fatalf("join = %+v (%v)", payload, err)
	}
	if apperr.ExitCode(err) != 3 {
		t.Fatalf("exit code = %d", apperr.ExitCode(err))
	}
}

func TestOnlyGHCRRefusalsNameThePackage(t *testing.T) {
	t.Parallel()
	refused := &errcode.ErrorResponse{StatusCode: http.StatusForbidden}
	missing := &errcode.ErrorResponse{StatusCode: http.StatusUnauthorized}
	memory := storagetest.NewMemory()
	for _, tc := range []struct {
		ref  string
		err  error
		want apperr.Code
	}{
		{"ghcr.io/team/app-enbu", refused, apperr.CodeGHCRAccessDenied},
		{"ghcr.io/team/app-enbu", missing, apperr.CodeInternal},
		{"registry.example/team/app-enbu", refused, apperr.CodeAccessDenied},
		{"ghcr.io/team", refused, apperr.CodeAccessDenied},
	} {
		store := withGHCRAccess(storagetest.Wrap(memory, storagetest.Hooks{
			Discover: func(context.Context, storage.Store, storage.Kind, string) ([]digest.Digest, error) {
				return nil, tc.err
			},
		}), tc.ref)
		_, err := store.Discover(bg, storage.KindState, "secrets/default")
		if got := apperr.CodeOf(apperr.Normalize(storageError(err))); got != tc.want {
			t.Errorf("%s %d: code = %s, want %s", tc.ref, tc.err.(*errcode.ErrorResponse).StatusCode, got, tc.want)
		}
	}
}

func TestGHCRSettingsURL(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ owner, pkg, login, want string }{
		{"Alice", "app-enbu", "alice", "https://github.com/users/Alice/packages/container/app-enbu/settings"},
		{"acme", "app-enbu", "alice", "https://github.com/orgs/acme/packages/container/app-enbu/settings"},
		{"acme", "team/app-enbu", "", "https://github.com/orgs/acme/packages/container/team%2Fapp-enbu/settings"},
	} {
		if got := ghcrSettingsURL(tc.owner, tc.pkg, tc.login); got != tc.want {
			t.Errorf("ghcrSettingsURL(%q, %q, %q) = %q, want %q", tc.owner, tc.pkg, tc.login, got, tc.want)
		}
	}
}

func TestDescribeGHCRPackage(t *testing.T) {
	t.Parallel()
	const ref = "oci://ghcr.io/alice/app-enbu"
	for _, tc := range []struct {
		name     string
		provider TokenProvider
		want     string
	}{
		{"signed in", apptest.Token("tok", "alice"), "https://github.com/users/alice/packages/container/app-enbu/settings"},
		{"token without a login", apptest.Token("tok", ""), ""},
		{"no provider", nil, ""},
	} {
		a := &App{TokenProvider: tc.provider}
		var result InitResult
		a.describeGHCRPackage(&result, ref)
		if result.GHCROwner != "alice" || result.GHCRPackage != "app-enbu" || result.GHCRSettingsURL != tc.want {
			t.Errorf("%s: %+v, want settings URL %q", tc.name, result, tc.want)
		}
	}
}
