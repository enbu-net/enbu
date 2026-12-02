package app

import (
	"context"
	"errors"
	"io/fs"
	"testing"

	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/identity"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

type identityVault map[string][]byte

func (v identityVault) Store(_, key string, value []byte) error {
	v[key] = append([]byte(nil), value...)
	return nil
}
func (v identityVault) Load(_, key string) ([]byte, error) {
	b, ok := v[key]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return append([]byte(nil), b...), nil
}
func (v identityVault) Delete(_, key string) error  { delete(v, key); return nil }
func (v identityVault) Probe(context.Context) error { return nil }

func TestInitializeReusesSavedIdentityAfterRegistrationFailure(t *testing.T) {
	t.Parallel()
	manager := &identity.Manager{Dir: t.TempDir(), Mode: "keyring", Vault: identityVault{}}
	fail := true
	registry := storagetest.Wrap(newMemRegistry(), storagetest.Hooks{
		Publish: func(ctx context.Context, next storage.Store, o storage.Object) error {
			if fail {
				return errors.New("registry offline")
			}
			return next.Publish(ctx, o)
		},
	})
	a := &App{DataDir: t.TempDir(), Storage: registry, Identities: manager, TokenProvider: &staticTokenProvider{token: "tok", username: "alice"},
		RepoDetector: &staticRepoDetector{owner: "o", repo: "r"}, RepositoryDir: t.TempDir()}
	cfg := config.NewProject()
	cfg.WorkspaceID = testWorkspaceID
	cfg.Storage = "local:///unused"
	if err := config.SaveProjectTo(a.RepositoryDir, cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := a.InitializeRepository(context.Background(), InitOptions{}); err == nil {
		t.Fatal("registration should fail")
	} else {
		var staged interface{ DiagnosticStage() string }
		if !errors.As(err, &staged) || staged.DiagnosticStage() != "init.load_control" {
			t.Fatalf("registration error missing diagnostic stage: %v", err)
		}
	}
	saved, err := manager.Info(context.Background(), testWorkspaceID)
	if err != nil {
		t.Fatal(err)
	}
	fail = false
	result, err := a.InitializeRepository(context.Background(), InitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if result.PublicKey != saved.Recipient {
		t.Fatal("registration retry changed identity")
	}
	// One device entry: a retry must not create another.
	if len(manager.Vault.(identityVault)) != 1 {
		t.Fatal("registration retry created another key")
	}
	if saved.DeviceID != result.DeviceID {
		t.Fatal("registration retry changed the signing key")
	}
}
