package app

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/enbu-net/enbu/app/apptest"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
	"github.com/opencontainers/go-digest"
)

func TestStorageURLValidation(t *testing.T) {
	t.Parallel()
	a := &App{DataDir: t.TempDir()}
	for _, raw := range []string{"", "https://example.com", "local://host/tmp/store", "local:relative", "local:///tmp/store?x=1", "s3://user:password@bucket", "oci://example.com/repo:tag"} {
		t.Run(raw, func(t *testing.T) {
			t.Parallel()

			if _, err := a.openStorage(context.Background(), &config.ProjectConfig{Storage: raw}); err == nil {
				t.Fatalf("accepted %q", raw)
			}
		})
	}
}

func TestS3StorageConfiguration(t *testing.T) {
	t.Parallel()
	a := &App{DataDir: t.TempDir()}
	cfg := &config.ProjectConfig{Storage: "s3://enbu-test/team/workspace/?endpoint=http://localhost:9000&region=us-east-1&path_style=true"}
	store, err := a.openStorage(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if store == nil {
		t.Fatal("no S3 store")
	}
	cfg.Storage = "s3://enbu-test/team/workspace/?endpoint=https://example.com/path"
	if _, err := a.openStorage(context.Background(), cfg); !apperr.Is(err, apperr.CodeInvalidArgument) {
		t.Fatalf("invalid S3 endpoint: %v", err)
	}
}

func TestHistoryOrdersRapidUpdates(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a := &App{DataDir: t.TempDir(), Storage: newMemRegistry(), Identities: &apptest.Identities{}}
	prepareApp(t, a, "default")
	if _, err := a.InitializeRepository(ctx, InitOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := a.AddSecret(ctx, Env("default"), "KEY", "0"); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 5; i++ {
		if err := a.EditSecret(ctx, Env("default"), "KEY", fmt.Sprint(i)); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := a.ListHistory(ctx, "default")
	if err != nil || len(entries) != 6 {
		t.Fatalf("%+v %v", entries, err)
	}
	if err := a.RestoreHistory(ctx, "default", 1); err != nil {
		t.Fatal(err)
	}
	secrets, err := a.ListSecrets(ctx, "default")
	if err != nil || secrets["KEY"] != "0" {
		t.Fatalf("%v %v", secrets, err)
	}
}

func TestInitializeRejectsCorruptControl(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a := &App{DataDir: t.TempDir(), Storage: newMemRegistry(), Identities: &apptest.Identities{}}
	prepareApp(t, a, "default")
	if _, err := a.InitializeRepository(ctx, InitOptions{}); err != nil {
		t.Fatal(err)
	}
	cfg, err := a.loadProject()
	if err != nil {
		t.Fatal(err)
	}
	genesis := digest.Digest(cfg.ControlGenesis)
	// The genesis object now holds bytes that are not that control, read by
	// a device that has not cached it.
	if err := os.RemoveAll(a.CacheDir()); err != nil {
		t.Fatal(err)
	}
	a.Storage = storagetest.Wrap(a.Storage, storagetest.Hooks{
		FetchHead: func(ctx context.Context, next storage.Store, kind storage.Kind, scope string, rev digest.Digest) ([]byte, error) {
			if kind == storage.KindControl && rev == genesis {
				return []byte("corrupt"), nil
			}
			return next.FetchHead(ctx, kind, scope, rev)
		},
	})
	if _, err := a.InitializeRepository(ctx, InitOptions{}); err == nil {
		t.Fatal("corrupt storage treated as successful initialization")
	}
}

// A repository with no trusted genesis must not adopt a workspace that storage
// already holds: nothing there says whose it is.
func TestInitializeRefusesAStorageThatAlreadyHoldsAWorkspace(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a := &App{DataDir: t.TempDir(), Storage: newMemRegistry(), Identities: &apptest.Identities{}}
	prepareApp(t, a, "default")
	if _, err := a.InitializeRepository(ctx, InitOptions{}); err != nil {
		t.Fatal(err)
	}
	other := &App{DataDir: t.TempDir(), Storage: a.Storage, Identities: &apptest.Identities{}}
	prepareApp(t, other, "default") // same workspace id, but no control_genesis
	if _, err := other.InitializeRepository(ctx, InitOptions{}); !apperr.Is(err, apperr.CodeIncompatibleStorage) {
		t.Fatalf("adopting an existing workspace without a genesis: %v", err)
	}
}
