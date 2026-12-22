package app

import (
	"context"
	"testing"

	"github.com/enbu-net/enbu/app/apptest"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/identity"
	"github.com/enbu-net/enbu/pkg/keystore"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

// failingIdentities fails every key creation with err.
type failingIdentities struct {
	apptest.Identities
	err error
}

func (f *failingIdentities) Create(context.Context, string) (*identity.Device, identity.PublicInfo, string, error) {
	return nil, identity.PublicInfo{}, "", f.err
}

// A keyring that cannot hold the new device key must reach the person as a
// keyring or identity error, not as "An unexpected error occurred".
func TestKeyCreationErrorsKeepTheirCode(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		err  error
		want apperr.Code
	}{
		"locked":  {&identity.UnavailableError{Reason: "keyring locked", Err: keystore.ErrLocked}, apperr.CodeKeyringLocked},
		"missing": {&identity.UnavailableError{Reason: "OS keyring unavailable", Err: keystore.ErrNoKeyring}, apperr.CodeIdentityUnavailable},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			store := storagetest.NewMemory()
			owner := &App{RepositoryDir: t.TempDir(), DataDir: t.TempDir(), Identities: &apptest.Identities{}, Storage: store}
			where, err := owner.ArtifactInit(ctx, "s3://test")
			if err != nil {
				t.Fatal(err)
			}
			a := &App{RepositoryDir: t.TempDir(), DataDir: t.TempDir(), Identities: &failingIdentities{err: tc.err}, Storage: store}
			if _, err := a.ArtifactInit(ctx, "s3://test"); !apperr.Is(err, tc.want) {
				t.Fatalf("ArtifactInit: %v, want %s", err, tc.want)
			}
			if _, err := a.ArtifactEnroll(ctx, where); !apperr.Is(err, tc.want) {
				t.Fatalf("ArtifactEnroll: %v, want %s", err, tc.want)
			}
		})
	}
}
