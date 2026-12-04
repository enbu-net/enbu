package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/enbu-net/enbu/app/apptest"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/clock"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

func migrationApp(t *testing.T) *App {
	t.Helper()
	a := &App{DataDir: t.TempDir(), Storage: newMemRegistry(), Identities: &apptest.Identities{}}
	prepareApp(t, a, "default")
	if _, err := a.InitializeRepository(context.Background(), InitOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := a.AddVariable(context.Background(), Env("default"), "", "KEY", "first"); err != nil {
		t.Fatal(err)
	}
	if err := a.EditVariable(context.Background(), Env("default"), "", "KEY", "second"); err != nil {
		t.Fatal(err)
	}
	return a
}

func TestMigrateStoragePreservesHistoryAndOldStorage(t *testing.T) {
	t.Parallel()
	a := migrationApp(t)
	ctx := context.Background()
	old := a.Storage
	target := newMemRegistry()
	s, err := a.openSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	next := *s.cfg
	next.Storage = "s3://new-bucket/team"
	if err := a.migrateStorage(ctx, s, target, &next); err != nil {
		t.Fatal(err)
	}
	cfg, err := a.loadProject()
	if err != nil || cfg.Storage != next.Storage {
		t.Fatalf("config %+v, %v", cfg, err)
	}
	for _, store := range []storage.Store{old, target} {
		a.Storage = store
		secrets, err := a.ListVariables(ctx, "default", "")
		if err != nil || secrets["KEY"] != "second" {
			t.Fatalf("secrets %v, %v", secrets, err)
		}
		history, err := a.ListHistory(ctx, "default")
		if err != nil || len(history) != 2 {
			t.Fatalf("history %v, %v", history, err)
		}
	}
}

func TestMigrateStorageFailureLeavesConfigUnchangedAndCanRetry(t *testing.T) {
	t.Parallel()
	a := migrationApp(t)
	ctx := context.Background()
	s, err := a.openSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	next := *s.cfg
	next.Storage = "s3://new-bucket/team"
	target := newMemRegistry()
	calls := 0
	failing := storagetest.Wrap(target, storagetest.Hooks{Publish: func(ctx context.Context, next storage.Store, o storage.Object) error {
		calls++
		if calls == 2 {
			return errors.New("synthetic copy failure")
		}
		return next.Publish(ctx, o)
	}})
	if err := a.migrateStorage(ctx, s, failing, &next); err == nil {
		t.Fatal("copy succeeded")
	}
	cfg, err := a.loadProject()
	if err != nil || cfg.Storage != s.cfg.Storage {
		t.Fatalf("config changed: %+v %v", cfg, err)
	}
	if err := a.migrateStorage(ctx, s, target, &next); err != nil {
		t.Fatal(err)
	}
}

func TestMigrateStorageRefusesSourceChanges(t *testing.T) {
	t.Parallel()
	a := migrationApp(t)
	ctx := context.Background()
	s, err := a.openSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	next := *s.cfg
	next.Storage = "s3://new-bucket/team"
	changed := false
	target := storagetest.Wrap(newMemRegistry(), storagetest.Hooks{Publish: func(ctx context.Context, next storage.Store, o storage.Object) error {
		if !changed {
			changed = true
			if err := a.EditVariable(ctx, Env("default"), "", "KEY", "third"); err != nil {
				return err
			}
		}
		return next.Publish(ctx, o)
	}})
	if err := a.migrateStorage(ctx, s, target, &next); !apperr.Is(err, apperr.CodeInvalidArgument) {
		t.Fatalf("got %v", err)
	}
	cfg, err := a.loadProject()
	if err != nil || cfg.Storage != s.cfg.Storage {
		t.Fatalf("config changed: %+v %v", cfg, err)
	}
}

func TestMigrateStorageRechecksSourceAfterWaitingForProjectLock(t *testing.T) {
	t.Parallel()
	a := migrationApp(t)
	if err := a.CreateEnvironment(bg, "staging"); err != nil {
		t.Fatal(err)
	}
	if err := a.AddVariable(t.Context(), Env("staging"), "", "KEY", "copy"); err != nil {
		t.Fatal(err)
	}
	fake := clock.NewFake()
	a.Runtime = &Runtime{Clock: fake}

	s, err := a.openSession(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	next := *s.cfg
	next.Storage = "s3://new-bucket/team"
	scope := storage.StateScope(s.workspace, resourceOf(t, a, "staging"))
	revisions, err := s.store.Discover(t.Context(), storage.KindState, scope)
	if err != nil || len(revisions) != 2 {
		t.Fatalf("staging revisions: %v %v", revisions, err)
	}
	held, err := a.lockProject(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = held.Close() }()

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- a.migrateStorage(ctx, s, newMemRegistry(), &next) }()
	if err := fake.BlockUntilContext(ctx, 1); err != nil {
		t.Fatalf("migration did not reach the project lock: %v", err)
	}
	for _, rev := range revisions {
		if err := s.store.Delete(t.Context(), storage.KindState, scope, rev); err != nil {
			t.Fatal(err)
		}
	}
	if err := held.Close(); err != nil {
		t.Fatal(err)
	}
	fake.Advance(time.Second)
	if err := <-result; err == nil {
		t.Fatal("migration enabled the destination after a source revision was removed")
	}
	cfg, err := a.loadProject()
	if err != nil || cfg.Storage != s.cfg.Storage {
		t.Fatalf("source was switched: %+v %v", cfg, err)
	}
}

func TestMigrateStorageRejectsCorruptCopy(t *testing.T) {
	t.Parallel()
	a := migrationApp(t)
	ctx := context.Background()
	s, err := a.openSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	next := *s.cfg
	next.Storage = "s3://new-bucket/team"
	target := storagetest.Wrap(newMemRegistry(), storagetest.Hooks{OpenPayload: func(context.Context, storage.Store, storage.Kind, string, digest.Digest) (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader([]byte("corrupted"))), nil
	}})
	if err := a.migrateStorage(ctx, s, target, &next); !apperr.Is(err, apperr.CodeUntrusted) {
		t.Fatalf("got %v", err)
	}
	cfg, err := a.loadProject()
	if err != nil || cfg.Storage != s.cfg.Storage {
		t.Fatalf("config changed: %+v %v", cfg, err)
	}
}

func TestMigrateStorageRefusesAnotherWorkspace(t *testing.T) {
	t.Parallel()
	a := migrationApp(t)
	other := migrationApp(t)
	ctx := context.Background()
	s, err := a.openSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	next := *s.cfg
	next.Storage = "s3://new-bucket/team"
	if err := a.migrateStorage(ctx, s, other.Storage, &next); !apperr.Is(err, apperr.CodeInvalidArgument) {
		t.Fatalf("got %v", err)
	}
}

func TestMigrateStorageUpdatesAncestorConfig(t *testing.T) {
	a := migrationApp(t)
	ctx := context.Background()
	parent := a.RepositoryDir
	child := filepath.Join(parent, "nested")
	if err := os.Mkdir(child, 0700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(child)
	a.RepositoryDir = ""
	s, err := a.openSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	next := *s.cfg
	next.Storage = "s3://new-bucket/team"
	if err := a.migrateStorage(ctx, s, newMemRegistry(), &next); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadProjectFrom(parent)
	if err != nil || cfg.Storage != next.Storage {
		t.Fatalf("parent config %+v %v", cfg, err)
	}
	if _, err := os.Stat(filepath.Join(child, "enbu.toml")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("created child config: %v", err)
	}
}

func TestMigrateStorageRefusesCompactionOnlyDestination(t *testing.T) {
	t.Parallel()
	a := migrationApp(t)
	ctx := context.Background()
	target := newMemRegistry()
	object := storagetest.Object(storage.KindCompaction, storage.StateScope("other", "secrets/other"), "compaction-only", "")
	if err := target.Publish(ctx, object); err != nil {
		t.Fatal(err)
	}
	s, err := a.openSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	next := *s.cfg
	next.Storage = "s3://new-bucket/team"
	if err := a.migrateStorage(ctx, s, target, &next); !apperr.Is(err, apperr.CodeInvalidArgument) {
		t.Fatalf("got %v", err)
	}
}

func TestMigrateStorageRefusesUnexaminedScopeRevisions(t *testing.T) {
	t.Parallel()
	a := migrationApp(t)
	ctx := context.Background()
	if err := a.CreateEnvironment(bg, "prod"); err != nil {
		t.Fatal(err)
	}
	if err := a.AddVariable(ctx, Env("prod"), "", "KEY", "hidden"); err != nil {
		t.Fatal(err)
	}
	cfg, err := a.loadProject()
	if err != nil {
		t.Fatal(err)
	}
	scope := storage.StateScope(cfg.WorkspaceID, resourceOf(t, a, "prod"))
	// A device that has never read prod finds it only by listing storage.
	a.DataDir = t.TempDir()
	a.Storage = storagetest.Wrap(a.Storage, storagetest.Hooks{Discover: func(ctx context.Context, next storage.Store, kind storage.Kind, bucket string) ([]digest.Digest, error) {
		revs, err := next.Discover(ctx, kind, bucket)
		if err != nil || kind != storage.KindState || bucket != scope {
			return revs, err
		}
		prefix := make([]digest.Digest, maxResourceProbes)
		for i := range prefix {
			prefix[i] = digest.SHA384.FromString(fmt.Sprint("missing", i))
		}
		return append(prefix, revs...), nil
	}})
	s, err := a.openSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	next := *s.cfg
	next.Storage = "s3://new-bucket/team"
	if err := a.migrateStorage(ctx, s, newMemRegistry(), &next); !apperr.Is(err, apperr.CodeInvalidArgument) {
		t.Fatalf("got %v", err)
	}
}

// A stale listing that leaves out key bundles still copies the bundle every
// revision names, so the copy opens.
func TestMigrateStorageCopiesBundlesTheListingMissed(t *testing.T) {
	t.Parallel()
	a := migrationApp(t)
	ctx := context.Background()
	old := a.Storage
	a.Storage = storagetest.Wrap(old, storagetest.Hooks{
		Discover: func(ctx context.Context, next storage.Store, kind storage.Kind, scope string) ([]digest.Digest, error) {
			if kind == storage.KindKeys {
				return nil, nil
			}
			return next.Discover(ctx, kind, scope)
		},
	})
	target := newMemRegistry()
	s, err := a.openSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	next := *s.cfg
	next.Storage = "s3://new-bucket/team"
	if err := a.migrateStorage(ctx, s, target, &next); err != nil {
		t.Fatal(err)
	}
	a.Storage = target
	if secrets, err := a.ListVariables(ctx, "default", ""); err != nil || secrets["KEY"] != "second" {
		t.Fatalf("secrets %v, %v", secrets, err)
	}
}

// A bundle naming an ancestor nobody can use (here junk under a bundle name)
// does not stop the migration: that ancestor closes only its own route.
func TestMigrateStorageSkipsAnUnusableAncestorBundle(t *testing.T) {
	t.Parallel()
	a := migrationApp(t)
	ctx := context.Background()
	s, err := a.openSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	resource := s.resource("default")
	scope := storage.StateScope(s.workspace, resource)
	junk := []byte("not a key bundle")
	junkRev := digest.SHA384.FromBytes(junk)
	if err := a.Storage.Publish(ctx, storage.Object{Kind: storage.KindKeys, Scope: scope, Rev: junkRev, Head: junk, Payload: []byte("x")}); err != nil {
		t.Fatal(err)
	}
	signer, err := loadSigner(a, s.workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = signer.Close() }()
	key := bytes.Repeat([]byte{5}, wsp.KeySize)
	chained, err := wsp.SealParent(key, bytes.Repeat([]byte{6}, wsp.KeySize), junkRev, make([]byte, wsp.NonceSize))
	if err != nil {
		t.Fatal(err)
	}
	payload, err := wsp.EncodeKeysPayload(wsp.KeysPayload{Wrapped: [][]byte{[]byte("w")}, Chain: []wsp.ChainedKey{{Parent: junkRev, Sealed: chained}}})
	if err != nil {
		t.Fatal(err)
	}
	k := wsp.Keys{Workspace: s.workspace, Resource: resource, Parents: []digest.Digest{junkRev}, Control: s.head.Digest,
		Readers: []signing.DeviceID{signer.Public().DeviceID()}, Payload: digest.SHA384.FromBytes(payload), KeyCommit: wsp.KeyCommitment(key), Author: signer.Public().DeviceID()}
	blob, err := wsp.SignKeys(k, signer)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Storage.Publish(ctx, storage.Object{Kind: storage.KindKeys, Scope: scope, Rev: digest.SHA384.FromBytes(blob), Head: blob, Payload: payload}); err != nil {
		t.Fatal(err)
	}
	target := newMemRegistry()
	next := *s.cfg
	next.Storage = "s3://new-bucket/team"
	if err := a.migrateStorage(ctx, s, target, &next); err != nil {
		t.Fatal(err)
	}
	a.Storage = target
	if secrets, err := a.ListVariables(ctx, "default", ""); err != nil || secrets["KEY"] != "second" {
		t.Fatalf("secrets %v, %v", secrets, err)
	}
}
