//go:build fixture

package app

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"uuid"

	"github.com/enbu-net/enbu/app/apptest"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/opencontainers/go-digest"
)

func TestLocalStorageNativePath(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "objects with spaces")
	path := "/" + strings.TrimPrefix(filepath.ToSlash(dir), "/")
	raw := (&url.URL{Scheme: "local", Path: path}).String()
	a := &App{DataDir: t.TempDir()}
	store, err := a.openStorage(&config.ProjectConfig{Storage: raw})
	if err != nil {
		t.Fatal(err)
	}
	signed := []byte("probe")
	if err := store.Publish(context.Background(), storage.Object{Kind: storage.KindRequest, Scope: storage.RequestScope(0), Rev: digest.SHA384.FromBytes(signed), Head: signed}); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(filepath.Join(dir, "revisions"))
	if err != nil || len(entries) != 1 {
		t.Fatalf("storage did not use local directory %q: %v", dir, err)
	}
}

func TestLocalWorkspaceWithoutGitHub(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a := &App{RepositoryDir: t.TempDir(), Identities: &apptest.Identities{}, DataDir: t.TempDir()}
	path := "/" + strings.TrimPrefix(filepath.ToSlash(t.TempDir()), "/")
	setStorageURL(a, (&url.URL{Scheme: "local", Path: path}).String())
	initialized, err := a.InitializeRepository(ctx, InitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if id, err := uuid.Parse(initialized.WorkspaceID); err != nil || id.String() != initialized.WorkspaceID {
		t.Fatalf("invalid initialized workspace ID: %+v, %v", initialized, err)
	}
	if err := a.AddVariable(ctx, Env("default"), "", "API_KEY", "secret"); err != nil {
		t.Fatal(err)
	}
	secrets, err := a.ListVariables(ctx, "default", "")
	if err != nil || secrets["API_KEY"] != "secret" {
		t.Fatalf("%v %v", secrets, err)
	}
	cfg, err := config.LoadProjectFrom(a.RepositoryDir)
	if err != nil {
		t.Fatal(err)
	}
	cfg.WorkspaceID = "11111111-1111-4111-8111-111111111111"
	if err := config.SaveProjectTo(a.RepositoryDir, cfg); err != nil {
		t.Fatal(err)
	}
	// This checkout pinned the original workspace, so another one is a change
	// of trust root before the genesis is even verified.
	if _, err := a.ListVariables(ctx, "default", ""); !apperr.Is(err, apperr.CodeTrustRootChanged) {
		t.Fatalf("workspace mismatch: %v", err)
	}
}
