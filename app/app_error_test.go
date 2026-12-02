package app

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
	"github.com/opencontainers/go-digest"
)

func TestExportedOperationNormalizesUnknownError(t *testing.T) {
	t.Parallel()
	cause := errors.New("backend failed")
	a := newTestApp(t, "owner", "repo", "default", mustKeyPair(t), nil)
	if err := os.RemoveAll(a.CacheDir()); err != nil { // nothing cached: every head comes from storage
		t.Fatal(err)
	}
	a.Storage = storagetest.Wrap(a.Storage, storagetest.Hooks{
		FetchHead: func(context.Context, storage.Store, storage.Kind, string, digest.Digest) ([]byte, error) {
			return nil, cause
		},
	})
	_, err := a.ListMembers(context.Background())
	var appErr *apperr.Error
	if !errors.As(err, &appErr) {
		t.Fatalf("ListMembers() error = %T, want *apperr.Error", err)
	}
	if appErr.Code() != apperr.CodeInternal {
		t.Fatalf("code = %q", appErr.Code())
	}
	if !errors.Is(err, cause) {
		t.Fatal("normalized error does not preserve the cause")
	}
}
