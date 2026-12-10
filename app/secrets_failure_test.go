package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/enbu-net/enbu/app/apptest"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
	"github.com/opencontainers/go-digest"
)

func TestSecretOperationsPropagateFailuresWithoutWriting(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, operation := range []struct {
		name string
		run  func(*App) error
	}{
		{"list", func(a *App) error { _, err := a.ListVariables(ctx, "default", ""); return err }},
		{"pull", func(a *App) error { _, _, _, err := a.PullDotEnv(ctx, "default"); return err }},
		{"add", func(a *App) error { return a.AddVariable(ctx, Env("default"), "", "NEW", "value") }},
		{"edit", func(a *App) error { return a.EditVariable(ctx, Env("default"), "", "KEY", "value") }},
		{"delete", func(a *App) error { return a.DeleteVariable(ctx, Env("default"), "", "KEY") }},
		{"sync", func(a *App) error { return SyncEnvironment(ctx, a, "default") }},
		{"restore", func(a *App) error { return a.RestoreHistory(ctx, "default", 1) }},
		{"diff", func(a *App) error { _, err := a.DiffHistory(ctx, "default", 1, 1); return err }},
	} {
		t.Run(operation.name, func(t *testing.T) {
			t.Parallel()

			for _, failure := range []string{"config", "identity", "storage", "ciphertext", "bundle"} {
				t.Run(failure, func(t *testing.T) {
					t.Parallel()

					kp := mustKeyPair(t)
					// One existing secret also gives history operations a revision.
					a := newTestApp(t, "owner", "repo", "default", kp, map[string]string{"KEY": "original"})
					cause := errors.New("dependency unavailable")
					wantCode := apperr.CodeInternal
					preserveCause := false
					base := a.Storage
					writes := 0
					countWrites := func(ctx context.Context, next storage.Store, o storage.Object) error {
						writes++
						return next.Publish(ctx, o)
					}
					a.Storage = storagetest.Wrap(base, storagetest.Hooks{Publish: countWrites})
					switch failure {
					case "config":
						if err := os.WriteFile(filepath.Join(a.RepositoryDir, "enbu.toml"), []byte("version = ["), 0o600); err != nil {
							t.Fatal(err)
						}
					case "identity":
						a.Identities = &apptest.Identities{}
						wantCode = apperr.CodeNotInitialized
					case "storage":
						a.Storage = storagetest.Wrap(base, storagetest.Hooks{
							Publish: countWrites,
							FetchHead: func(ctx context.Context, next storage.Store, kind storage.Kind, scope string, rev digest.Digest) ([]byte, error) {
								return nil, cause
							},
							Discover: func(context.Context, storage.Store, storage.Kind, string) ([]digest.Digest, error) {
								return nil, cause
							},
						})
						preserveCause = true
					case "ciphertext", "bundle":
						// A legitimately signed revision whose ciphertext is bad becomes the
						// only head: signatures pass, so the failure is the decrypt or the
						// bundle parse itself.
						s, err := a.openSession(ctx)
						if err != nil {
							t.Fatal(err)
						}
						sv, err := s.loadResource(ctx, s.resource("default"))
						if err != nil {
							t.Fatal(err)
						}
						data := sealFor(t, base, a, s.workspace, s.resource("default"), s.head.Digest, []byte("invalid JSON"), kp.PublicKey)
						if failure == "ciphertext" {
							data.ciphertext = []byte("invalid ciphertext")
						} else {
							wantCode = apperr.CodeUntrusted
						}
						publishRevision(t, base, a, s.workspace, s.resource("default"), s.head.Digest, data, sv.Heads[0].Digest)
						s.Close()
						writes = 0
					}
					err := operation.run(a)
					if !apperr.Is(err, wantCode) {
						t.Fatalf("error = %v, want %s", err, wantCode)
					}
					if preserveCause && !errors.Is(err, cause) {
						t.Fatalf("error = %v, want cause %v", err, cause)
					}
					if writes != 0 {
						t.Fatalf("%d writes after a failure", writes)
					}
				})
			}
		})
	}
}

func TestSecretWritesRejectUntrustedControl(t *testing.T) {
	t.Parallel()
	for _, operation := range []struct {
		name string
		run  func(*App) error
	}{
		{"add", func(a *App) error { return a.AddVariable(context.Background(), Env("default"), "", "NEW", "value") }},
		{"edit", func(a *App) error { return a.EditVariable(context.Background(), Env("default"), "", "KEY", "value") }},
		{"delete", func(a *App) error { return a.DeleteVariable(context.Background(), Env("default"), "", "KEY") }},
		{"sync", func(a *App) error { return SyncEnvironment(context.Background(), a, "default") }},
		{"restore", func(a *App) error { return a.RestoreHistory(context.Background(), "default", 1) }},
	} {
		t.Run(operation.name, func(t *testing.T) {
			t.Parallel()

			a := newTestApp(t, "owner", "repo", "default", mustKeyPair(t), map[string]string{"KEY": "original"})
			base := a.Storage
			writes := 0
			cfg, err := a.loadProject()
			if err != nil {
				t.Fatal(err)
			}
			genesis := digest.Digest(cfg.ControlGenesis)
			// A device that never fetched the genesis has no cached copy to fall back on.
			a.DataDir = t.TempDir()
			// The genesis object is replaced by bytes that are not that control.
			a.Storage = storagetest.Wrap(base, storagetest.Hooks{
				FetchHead: func(ctx context.Context, next storage.Store, kind storage.Kind, scope string, rev digest.Digest) ([]byte, error) {
					if kind == storage.KindControl && rev == genesis {
						return []byte("not a control"), nil
					}
					return next.FetchHead(ctx, kind, scope, rev)
				},
				Publish: func(ctx context.Context, next storage.Store, o storage.Object) error {
					writes++
					return next.Publish(ctx, o)
				},
			})
			err = operation.run(a)
			if !apperr.Is(err, apperr.CodeUntrusted) || writes != 0 {
				t.Fatalf("error=%v writes=%d, want untrusted_state without writes", err, writes)
			}
		})
	}
}

func TestPullToFilePreservesExistingFileOnFailure(t *testing.T) {
	t.Parallel()
	for _, failure := range []string{"decryption"} {
		t.Run(failure, func(t *testing.T) {
			t.Parallel()

			a := newTestApp(t, "owner", "repo", "default", mustKeyPair(t), map[string]string{"KEY": "new"})
			output := filepath.Join(a.RepositoryDir, ".env")
			if err := os.WriteFile(output, []byte("original"), 0o600); err != nil {
				t.Fatal(err)
			}
			if failure == "decryption" {
				store := &apptest.Identities{}
				other := mustKeyPair(t)
				store.Use(testWorkspaceID, other.Identity, nil)
				a.Identities = store
			}
			if _, err := a.PullToFolder(context.Background(), "default", PullOptions{ConfirmAll: true}); err == nil {
				t.Fatal("expected failure")
			}
			got, err := os.ReadFile(output)
			if err != nil || string(got) != "original" {
				t.Fatalf("existing file = %q, %v", got, err)
			}
		})
	}
}

func TestPullEnvironmentUsesTheEnvironmentsOutput(t *testing.T) {
	t.Parallel()
	a := newTestApp(t, "owner", "repo", "staging", mustKeyPair(t), map[string]string{"KEY": "value"})
	result, err := a.PullEnvironment(context.Background(), "staging")
	if err != nil {
		t.Fatal(err)
	}
	if result.Environment != "staging" || result.Output != ".env.staging" || !reflect.DeepEqual(result.Variables, map[string]string{"KEY": "value"}) {
		t.Fatalf("result = %#v", result)
	}
}
