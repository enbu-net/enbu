package app

import (
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/enbu-net/enbu/app/apptest"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

func TestNormalizeError(t *testing.T) {
	t.Parallel()
	for cause, want := range map[error]apperr.Code{
		artifact.ErrConflict: apperr.CodeConflict, artifact.ErrControlFork: apperr.CodeControlForked,
		artifact.ErrAuthority: apperr.CodeAccessDenied, artifact.ErrIncompleteCut: apperr.CodeUntrusted,
		storage.ErrCorrupt: apperr.CodeUntrusted, storage.ErrNotFound: apperr.CodeUnavailable,
		artifact.ErrDependency: apperr.CodeUnavailable, apperr.Wrap(apperr.CodeConflict, "", artifact.ErrAuthority, nil): apperr.CodeConflict,
	} {
		err := fmt.Errorf("reading object: %w", cause)
		normalizeError(&err)
		normalizeError(&err)
		if !errors.Is(err, cause) || !apperr.Is(err, want) {
			t.Fatalf("%v became %v, want %s", cause, err, want)
		}
	}
}

func TestProjectIdentityAndStorage(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	a := &App{RepositoryDir: t.TempDir(), DataDir: t.TempDir(), RepoDetector: apptest.Repo("Test", "Example"), Identities: &apptest.Identities{}, Storage: storagetest.NewMemory()}
	url, err := a.DefaultStorageURL(ctx)
	if err != nil || url != "oci://ghcr.io/test/example-enbu" {
		t.Fatal(url, err)
	}
	path := filepath.Join(a.RepositoryDir, ArtifactDescriptor)
	if _, err := a.InitArtifactRepository(ctx, path, url); err != nil {
		t.Fatal(err)
	}
	info, _, err := a.CreateIdentity(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got, err := a.IdentityInfo(ctx)
	if err != nil || !reflect.DeepEqual(got, info) {
		t.Fatal(got, err)
	}
}
