package storage_test

import (
	"context"
	"errors"
	"io"
	"testing"

	"github.com/opencontainers/go-digest"

	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

var errRefused = errors.New("refused")

// refusing fails every operation, so each one must come back reworded.
type refusing struct{}

func (refusing) Publish(context.Context, storage.Object) error { return errRefused }
func (refusing) FetchHead(context.Context, storage.Kind, string, digest.Digest) ([]byte, error) {
	return nil, errRefused
}
func (refusing) OpenPayload(context.Context, storage.Kind, string, digest.Digest) (io.ReadCloser, error) {
	return nil, errRefused
}
func (refusing) Discover(context.Context, storage.Kind, string) ([]digest.Digest, error) {
	return nil, errRefused
}
func (refusing) DiscoverRequests(context.Context) ([]storage.RequestRef, error) {
	return nil, errRefused
}
func (refusing) Scopes(context.Context) ([]string, error) { return nil, errRefused }
func (refusing) Delete(context.Context, storage.Kind, string, digest.Digest) error {
	return errRefused
}
func (refusing) CanDelete() bool { return false }

func TestMapErrorsRewordsEveryOperation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	reworded := errors.New("reworded")
	store := storage.MapErrors(refusing{}, func(err error) error {
		if !errors.Is(err, errRefused) {
			t.Fatalf("mapped %v", err)
		}
		return reworded
	})
	rev := digest.SHA384.FromString("x")
	for name, call := range map[string]func() error{
		"Publish": func() error { return store.Publish(ctx, storage.Object{}) },
		"FetchHead": func() error {
			_, err := store.FetchHead(ctx, storage.KindState, "secrets/default", rev)
			return err
		},
		"OpenPayload": func() error {
			_, err := store.OpenPayload(ctx, storage.KindState, "secrets/default", rev)
			return err
		},
		"Discover": func() error {
			_, err := store.Discover(ctx, storage.KindState, "secrets/default")
			return err
		},
		"DiscoverRequests": func() error {
			_, err := store.DiscoverRequests(ctx)
			return err
		},
		"Scopes": func() error {
			_, err := store.Scopes(ctx)
			return err
		},
		"Delete": func() error { return store.Delete(ctx, storage.KindState, "secrets/default", rev) },
	} {
		if err := call(); !errors.Is(err, reworded) {
			t.Errorf("%s = %v, want the reworded error", name, err)
		}
	}
	if storage.CanDelete(store) {
		t.Fatal("the wrapper hides that its store cannot delete")
	}
}

func TestMapErrorsLeavesSuccessAlone(t *testing.T) {
	t.Parallel()
	store := storage.MapErrors(storagetest.NewMemory(), func(err error) error {
		t.Fatalf("mapped %v on success", err)
		return err
	})
	if _, err := store.Scopes(context.Background()); err != nil {
		t.Fatal(err)
	}
}
