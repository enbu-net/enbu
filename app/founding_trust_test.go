package app

import (
	"context"
	"errors"
	"testing"

	"github.com/enbu-net/enbu/app/apptest"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/storage"
	storagetest "github.com/enbu-net/enbu/pkg/storage/storagetest"
	"github.com/enbu-net/enbu/pkg/wsp"
	digest "github.com/opencontainers/go-digest"
)

// foundingApp is a first device on empty storage whose publication of the
// genesis control goes through publish, so a test can watch or fail the moment.
func foundingApp(t *testing.T, publish func(ctx context.Context, data []byte) error) *App {
	t.Helper()
	a := &App{Identities: &apptest.Identities{}, DataDir: t.TempDir()}
	a.Storage = storagetest.Wrap(newMemRegistry(), storagetest.Hooks{
		Publish: func(ctx context.Context, next storage.Store, o storage.Object) error {
			if o.Kind == storage.KindControl && publish != nil {
				if err := publish(ctx, o.Head); err != nil {
					return err
				}
			}
			return next.Publish(ctx, o)
		},
	})
	prepareApp(t, a, "default")
	return a
}

func genesisInConfig(t *testing.T, a *App) string {
	t.Helper()
	cfg, err := a.loadProject()
	if err != nil {
		t.Fatal(err)
	}
	return cfg.ControlGenesis
}

// A publish whose reply was lost has stored the genesis although init failed.
// The retry recognises the genesis by this device's signature and adopts it
// instead of refusing the storage or founding a second workspace.
func TestLostPublishReplyAdoptsTheOwnGenesisOnRetry(t *testing.T) {
	t.Parallel()
	lose := true
	a := &App{Identities: &apptest.Identities{}, DataDir: t.TempDir()}
	a.Storage = storagetest.Wrap(newMemRegistry(), storagetest.Hooks{
		Publish: func(ctx context.Context, next storage.Store, o storage.Object) error {
			if err := next.Publish(ctx, o); err != nil {
				return err
			}
			if o.Kind == storage.KindControl && lose {
				return errors.New("connection reset after the upload")
			}
			return nil
		},
	})
	prepareApp(t, a, "default")
	if _, err := a.InitializeRepository(bg, InitOptions{}); err == nil {
		t.Fatal("init succeeded although the publish reply was lost")
	}
	revs, err := a.Storage.Discover(bg, storage.KindControl, "")
	if err != nil || len(revs) != 1 {
		t.Fatalf("published controls: %v %v", revs, err)
	}
	if g := genesisInConfig(t, a); g != "" {
		t.Fatalf("enbu.toml names %s before the publish was confirmed", g)
	}
	lose = false
	result, err := a.InitializeRepository(bg, InitOptions{})
	if err != nil {
		t.Fatalf("retry: %v", err)
	}
	if !result.Founded || result.ControlGenesis != string(revs[0]) || genesisInConfig(t, a) != string(revs[0]) {
		t.Fatalf("retry did not adopt the published genesis %s: %+v", revs[0], result)
	}
	if after, err := a.Storage.Discover(bg, storage.KindControl, ""); err != nil || len(after) != 1 {
		t.Fatalf("retry published another genesis: %v %v", after, err)
	}
}

// A publish that failed stored nothing, so the retry simply founds again.
func TestFailedPublishFoundsAgainOnRetry(t *testing.T) {
	t.Parallel()
	fail := true
	a := foundingApp(t, func(context.Context, []byte) error {
		if fail {
			return errors.New("storage unavailable")
		}
		return nil
	})
	if _, err := a.InitializeRepository(bg, InitOptions{}); err == nil {
		t.Fatal("init succeeded although the control could not be published")
	}
	if g := genesisInConfig(t, a); g != "" {
		t.Fatalf("enbu.toml names %s although nothing was published", g)
	}
	fail = false
	result, err := a.InitializeRepository(bg, InitOptions{})
	if err != nil {
		t.Fatalf("retry: %v", err)
	}
	if !result.Founded || genesisInConfig(t, a) != result.ControlGenesis {
		t.Fatalf("the retry did not found the workspace: %+v", result)
	}
}

// Another device's genesis of the same workspace ID in storage is not this
// device's lost founding, so founding refuses the storage.
func TestFoundingRefusesAnotherDevicesGenesis(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	bob := newDevice(t, alice)
	setGenesis(t, bob, "")
	before, err := bob.Storage.Discover(bg, storage.KindControl, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bob.InitializeRepository(bg, InitOptions{}); !apperr.Is(err, apperr.CodeIncompatibleStorage) {
		t.Fatalf("founded over another device's genesis: %v", err)
	}
	if after, err := bob.Storage.Discover(bg, storage.KindControl, ""); err != nil || len(after) != len(before) {
		t.Fatalf("a genesis was published: %v %v", after, err)
	}
	if g := genesisOf(t, bob); g != "" {
		t.Fatalf("enbu.toml records %s", g)
	}
}

// A device with no pin for the genesis enbu.toml names, signed by someone
// else, has not founded it: its repository pin must not move to it.
func TestAnotherDevicesConfiguredGenesisIsNotAdopted(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	shared := alice.Storage
	bob := newDevice(t, alice)
	cfg, err := bob.loadProject()
	if err != nil {
		t.Fatal(err)
	}
	own := *cfg
	own.WorkspaceID = "44444444-4444-4444-8444-444444444444"
	own.ControlGenesis = ""
	if err := config.SaveProjectTo(bob.RepositoryDir, &own); err != nil {
		t.Fatal(err)
	}
	bob.Storage = newMemRegistry()
	if _, err := bob.InitializeRepository(bg, InitOptions{}); err != nil {
		t.Fatalf("bob founding his own workspace: %v", err)
	}
	before, err := bob.trust().Repository(bob.repositoryKey())
	if err != nil || before.Workspace != own.WorkspaceID {
		t.Fatalf("repository pin: %+v %v", before, err)
	}

	bob.Storage = shared
	if err := config.SaveProjectTo(bob.RepositoryDir, cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := bob.InitializeRepository(bg, InitOptions{}); !apperr.Is(err, apperr.CodeTrustRootChanged) {
		t.Fatalf("alice's genesis treated as bob's founding: %v", err)
	}
	if after, err := bob.trust().Repository(bob.repositoryKey()); err != nil || after != before {
		t.Fatalf("the repository pin moved: %+v %v", after, err)
	}
}

// A storage failure while looking for this device's own genesis is returned,
// even when the next read would succeed, and pins nothing.
func TestConfiguredGenesisLookupFailureIsReturned(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	bob := newDevice(t, alice)
	failed := false
	bob.Storage = storagetest.Wrap(alice.Storage, storagetest.Hooks{
		FetchHead: func(ctx context.Context, next storage.Store, kind storage.Kind, scope string, rev digest.Digest) ([]byte, error) {
			if !failed {
				failed = true
				return nil, storage.ErrCorrupt
			}
			return next.FetchHead(ctx, kind, scope, rev)
		},
	})
	if _, err := bob.InitializeRepository(bg, InitOptions{}); !apperr.Is(err, apperr.CodeUntrusted) {
		t.Fatalf("lookup failure: %v", err)
	}
	if pinned, err := bob.trust().Pinned(mustWorkspace(t, bob)); err != nil || pinned != (wsp.Root{}) {
		t.Fatalf("pinned after a failed lookup: %+v %v", pinned, err)
	}
}

// History written by a member who has since been removed is still history.

func TestFoundingNewWorkspaceRetriesAfterVerificationDisconnect(t *testing.T) {
	t.Parallel()
	a := newAlice(t)
	cfg := config.NewProject()
	if err := config.SaveProjectTo(a.RepositoryDir, cfg); err != nil {
		t.Fatal(err)
	}
	published, offline := false, true
	a.Storage = storagetest.Wrap(storagetest.NewMemory(), storagetest.Hooks{
		Publish: func(ctx context.Context, next storage.Store, o storage.Object) error {
			if err := next.Publish(ctx, o); err != nil {
				return err
			}
			if o.Kind == storage.KindControl {
				published = true
			}
			return nil
		},
		Discover: func(ctx context.Context, next storage.Store, k storage.Kind, scope string) ([]digest.Digest, error) {
			if published && offline {
				return nil, errors.New("disconnected during verification")
			}
			return next.Discover(ctx, k, scope)
		},
	})
	if _, err := a.InitializeRepository(bg, InitOptions{}); err == nil {
		t.Fatal("verification unexpectedly succeeded")
	}
	genesis := genesisInConfig(t, a)
	if genesis == "" {
		t.Fatal("the published genesis was not recorded")
	}
	offline = false
	result, err := a.InitializeRepository(bg, InitOptions{})
	if err != nil {
		t.Fatalf("retry new workspace in pinned checkout: %v", err)
	}
	if result.ControlGenesis != genesis || result.WorkspaceID != cfg.WorkspaceID {
		t.Fatal("retry changed workspace or root")
	}
}
