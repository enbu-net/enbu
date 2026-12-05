package app

import (
	"context"
	"crypto/rand"
	"strings"
	"testing"

	apptest "github.com/enbu-net/enbu/app/apptest"
	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/environment"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

// sealed is a revision payload as a test hands it to publishRevision: the
// ciphertext and the key bundle the State names for it.
type sealed struct {
	keys       digest.Digest
	ciphertext []byte
	key        []byte // the bundle's key, when the test sealed it
}

// rawPayload is a payload that no key bundle sealed, such as junk or a replay.
func rawPayload(ciphertext []byte) sealed {
	return sealed{keys: digest.SHA384.FromString("no such key bundle"), ciphertext: ciphertext}
}

// sealFor publishes a key bundle of resource that author signs at control,
// with a fresh key wrapped for recipients, and seals plaintext with it. The
// bundle lists only its author as a reader; whom the key is really wrapped
// for is up to the test.
func sealFor(t *testing.T, store storage.Store, author *App, workspace, resource string, control digest.Digest, plaintext []byte, recipients ...string) sealed {
	t.Helper()
	signer, err := loadSigner(author, workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = signer.Close() }()
	key := make([]byte, wsp.KeySize)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	wrapped, err := age.EncryptForPublicKeys(key, recipients)
	if err != nil {
		t.Fatal(err)
	}
	payload, err := wsp.EncodeKeysPayload(wsp.KeysPayload{Wrapped: [][]byte{wrapped}})
	if err != nil {
		t.Fatal(err)
	}
	k := wsp.Keys{Workspace: workspace, Resource: resource, Control: control, Readers: []signing.DeviceID{signer.Public().DeviceID()},
		Payload: digest.SHA384.FromBytes(payload), KeyCommit: wsp.KeyCommitment(key), Author: signer.Public().DeviceID()}
	blob, err := wsp.SignKeys(k, signer)
	if err != nil {
		t.Fatal(err)
	}
	rev := digest.SHA384.FromBytes(blob)
	if err := store.Publish(bg, storage.Object{Kind: storage.KindKeys, Scope: k.Scope(), Rev: rev, Head: blob, Payload: payload}); err != nil {
		t.Fatal(err)
	}
	nonce := make([]byte, wsp.NonceSize)
	if _, err := rand.Read(nonce); err != nil {
		t.Fatal(err)
	}
	ciphertext, err := wsp.Seal(key, plaintext, wsp.StateAD(rev), nonce)
	if err != nil {
		t.Fatal(err)
	}
	return sealed{keys: rev, ciphertext: ciphertext, key: key}
}

// publishRevision signs a State as author and publishes it with the given
// payload, the way a writer would. control names the Control revision the
// author claims to have seen. It returns the revision.
func publishRevision(t *testing.T, store storage.Store, author *App, workspace, resource string, control digest.Digest, payload sealed, parents ...digest.Digest) digest.Digest {
	t.Helper()
	return publishRevisionAt(t, store, author, workspace, resource, control, payload, 1700000000, parents...)
}

// publishRevisionAt is publishRevision with a fixed creation time, so history
// ordering does not depend on the wall clock.
func publishRevisionAt(t *testing.T, store storage.Store, author *App, workspace, resource string, control digest.Digest, payload sealed, createdAt int64, parents ...digest.Digest) digest.Digest {
	t.Helper()
	signer, err := loadSigner(author, workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = signer.Close() }()
	st := wsp.State{Workspace: workspace, Resource: resource, Parents: parents, Control: control,
		Ciphertext: digest.SHA384.FromBytes(payload.ciphertext), Keys: payload.keys, Author: signer.Public().DeviceID(), CreatedAt: createdAt}
	blob, err := wsp.SignState(st, signer)
	if err != nil {
		t.Fatal(err)
	}
	rev := digest.SHA384.FromBytes(blob)
	if err := store.Publish(bg, storage.Object{Kind: storage.KindState, Scope: st.Scope(), Rev: rev, Head: blob, Payload: payload.ciphertext}); err != nil {
		t.Fatal(err)
	}
	return rev
}

// revisionsOf lists the revisions storage shows for env.
func revisionsOf(t *testing.T, a *App, env string) []digest.Digest {
	t.Helper()
	cfg, err := a.loadProject()
	if err != nil {
		t.Fatal(err)
	}
	resource := cfg.Resource(env)
	if s, err := a.openCatalog(bg); err == nil {
		if s.cfg.HasEnvironment(env) {
			resource = s.resource(env)
		}
		s.Close()
	}
	revs, err := a.Storage.Discover(bg, storage.KindState, storage.StateScope(cfg.WorkspaceID, resource))
	if err != nil {
		t.Fatal(err)
	}
	return revs
}

var bg = context.Background()

// newDevice is another machine of the same repository: it shares the storage
// and the committed enbu.toml (including control_genesis) but has its own keys
// and its own local checkpoints.
func newDevice(t *testing.T, alice *App) *App {
	t.Helper()
	b := &App{DataDir: t.TempDir(), Storage: alice.Storage, Identities: &apptest.Identities{}, RepositoryDir: t.TempDir(),
		TokenProvider: &staticTokenProvider{token: "tok", username: "bob"}, RepoDetector: &staticRepoDetector{owner: "owner", repo: "repo"}}
	cfg, err := alice.loadProject()
	if err != nil {
		t.Fatal(err)
	}
	if err := config.SaveProjectTo(b.RepositoryDir, cfg); err != nil {
		t.Fatal(err)
	}
	return b
}

// newAlice is the founder: a workspace with one admin and one secret.
func newAlice(t *testing.T) *App {
	t.Helper()
	a := newTestApp(t, "owner", "repo", "default", mustKeyPair(t), map[string]string{"KEY": "v1"})
	// A no-op when the workspace was initialized through the real flow.
	if err := apptest.Control(bg, a.Storage, a.RepositoryDir, a.Identities); err != nil {
		t.Fatal(err)
	}
	return a
}

type joined struct{ DeviceID, Fingerprint string }

// requestJoin makes d ask to join the workspace, as `enbu init` does for a
// device that is not a member.
func requestJoin(t *testing.T, d *App) joined {
	t.Helper()
	id, err := apptest.JoinRequest(bg, d.Storage, mustWorkspace(t, d), d.Identities, d.clock())
	if err != nil {
		t.Fatal(err)
	}
	return joined{DeviceID: id, Fingerprint: signing.DeviceID(id).Fingerprint()}
}

func mustWorkspace(t *testing.T, a *App) string {
	t.Helper()
	id, err := a.WorkspaceID()
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// loadSigner returns the saved signing key of a's device in workspace.
func loadSigner(a *App, workspace string) (signing.Signer, error) {
	d, err := a.Identities.Load(context.Background(), workspace)
	if err != nil {
		return nil, err
	}
	_ = d.Identity.Close()
	return d.Signer, nil
}

// createSigner creates or reuses a's device in workspace and returns its signing key.
func createSigner(a *App, workspace string) (signing.Signer, error) {
	d, _, _, err := a.Identities.Create(context.Background(), workspace)
	if err != nil {
		return nil, err
	}
	_ = d.Identity.Close()
	return d.Signer, nil
}

// resourceOf is the storage resource of env as a lists it.
func resourceOf(t *testing.T, a *App, env string) string {
	t.Helper()
	s, err := a.openCatalog(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if !s.cfg.HasEnvironment(env) {
		t.Fatalf("environment %q is not listed: %v", env, s.cfg.EnvironmentNames())
	}
	return s.resource(env)
}

// targetOf is the EnvironmentTarget a frontend shows for env.
func targetOf(t *testing.T, a *App, env string) EnvironmentTarget {
	t.Helper()
	return EnvironmentTarget{WorkspaceID: mustWorkspace(t, a), Environment: env, Incarnation: strings.TrimPrefix(resourceOf(t, a, env), environment.ResourcePrefix)}
}

// setStorageURL points a at the storage url names, in place of enbu.toml's
// (Runtime.StorageURL); "" lets it read enbu.toml again.
func setStorageURL(a *App, url string) {
	a.Runtime = a.runtimeWith(func(r *Runtime) { r.StorageURL = url })
}
