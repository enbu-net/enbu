package storage_test

import (
	"context"
	"errors"
	"testing"

	"github.com/opencontainers/go-digest"

	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

func TestMapErrorsRewordsEveryFailureAndNothingElse(t *testing.T) {
	ctx := context.Background()
	cause := errors.New("refused")
	reworded := errors.New("reworded")
	failing := storagetest.Wrap(storagetest.NewMemory(), storagetest.Hooks{
		Discover: func(context.Context, storage.Store, storage.Kind, string) ([]digest.Digest, error) {
			return nil, cause
		},
	})
	store := storage.MapErrors(failing, func(err error) error {
		if !errors.Is(err, cause) {
			t.Fatalf("mapped %v", err)
		}
		return reworded
	})
	if _, err := store.Discover(ctx, storage.KindState, "secrets/default"); !errors.Is(err, reworded) {
		t.Fatalf("Discover = %v", err)
	}
	if _, err := store.Scopes(ctx); err != nil {
		t.Fatalf("Scopes = %v", err)
	}
	if !storage.CanDelete(store) {
		t.Fatal("the wrapper hides that its store can delete")
	}
}
