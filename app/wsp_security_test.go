package app

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/enbu-net/enbu/app/apptest"
	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/storage"
	storagetest "github.com/enbu-net/enbu/pkg/storage/storagetest"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/fxamacker/cbor/v2"
	digest "github.com/opencontainers/go-digest"
)

func TestJoinApproveAndShareSecrets(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	bob := newDevice(t, alice)
	res, err := bob.InitializeRepository(bg, InitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Pending || res.Fingerprint == "" || res.Mode != "join" || !res.HasSecrets {
		t.Fatalf("join result: %+v", res)
	}
	// A pending device is not a principal: it can neither read nor write.
	if _, err := bob.ListSecrets(bg, "default"); !apperr.Is(err, apperr.CodeNotMember) {
		t.Fatalf("pending device read secrets: %v", err)
	}
	if err := bob.AddSecret(bg, Env("default"), "BOB", "x"); !apperr.Is(err, apperr.CodeNotMember) {
		t.Fatalf("pending device wrote secrets: %v", err)
	}
	// Environment names are encrypted, so a pending device cannot even tell
	// which ones exist.
	if _, err := bob.ListSecrets(bg, "missing"); !apperr.Is(err, apperr.CodeNotMember) {
		t.Fatalf("pending device read an unknown environment: %v", err)
	}
	if err := bob.AddSecret(bg, Env("missing"), "BOB", "x"); !apperr.Is(err, apperr.CodeNotMember) {
		t.Fatalf("pending device wrote an unknown environment: %v", err)
	}
	// Alice picks bob from the list.
	reqs, err := alice.ListJoinRequests(bg)
	if err != nil || len(reqs) != 1 || reqs[0].DeviceID != res.DeviceID || reqs[0].Fingerprint != res.Fingerprint {
		t.Fatalf("requests: %+v %v", reqs, err)
	}
	if err := alice.ApproveMember(bg, reqs[0].DeviceID, ""); err != nil {
		t.Fatal(err)
	}
	if reqs, _ = alice.ListJoinRequests(bg); len(reqs) != 0 {
		t.Fatalf("approved request still listed: %+v", reqs)
	}
	// Approval re-encrypts, so bob decrypts what alice wrote before.
	got, err := bob.ListSecrets(bg, "default")
	if err != nil || !reflect.DeepEqual(got, map[string]string{"KEY": "v1"}) {
		t.Fatalf("bob reads: %v %v", got, err)
	}
	if err := bob.AddSecret(bg, Env("default"), "BOB", "x"); err != nil {
		t.Fatal(err)
	}
	if got, err = alice.ListSecrets(bg, "default"); err != nil || got["BOB"] != "x" {
		t.Fatalf("alice reads bob's write: %v %v", got, err)
	}
	members, err := alice.ListMembers(bg)
	if err != nil || len(members) != 2 {
		t.Fatalf("members: %+v %v", members, err)
	}
	selfCount := 0
	for _, m := range members {
		if m.Self {
			selfCount++
		}
	}
	if selfCount != 1 {
		t.Fatalf("self flag: %+v", members)
	}
}

// Storage write access alone must not make anyone a recipient: only the signed
// Control lists them, so objects planted in storage change nothing.
func TestRecipientInjection(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	attacker := mustKeyPair(t)
	ws := mustWorkspace(t, alice)
	// Junk in the request namespace, and a Control nobody with authority signed.
	for _, junk := range [][]byte{[]byte(attacker.PublicKey), []byte("recipient-0000")} {
		if _, err := wsp.PublishJoinRequest(bg, alice.Storage, junk); err != nil {
			t.Fatal(err)
		}
	}
	mallory := newDevice(t, alice)
	requestJoin(t, mallory)
	ms, _ := loadSigner(mallory, ws)
	defer func() { _ = ms.Close() }()
	s, err := alice.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	self := wsp.Principal{ID: ms.Public().DeviceID(), Signing: ms.Public(), Recipient: attacker.PublicKey}
	forged, err := wsp.SignControl(&s.head.Control, wsp.Control{Workspace: ws, Parents: []digest.Digest{s.head.Digest}, Height: s.head.Height + 1, Author: self.ID,
		Policy: s.head.Policy, Bindings: append(append([]wsp.Binding{}, s.head.Bindings...), wsp.Binding{Device: self.ID, Role: "admin"}),
		Principals: append(append([]wsp.Principal{}, s.head.Principals...), self)}, ms)
	if err != nil {
		t.Fatal(err)
	}
	if err := alice.Storage.Publish(bg, storage.Object{Kind: storage.KindControl, Rev: digest.FromBytes(forged), Head: forged}); err != nil {
		t.Fatal(err)
	}

	if err := alice.AddSecret(bg, Env("default"), "NEW", "secret"); err != nil {
		t.Fatal(err)
	}
	members, err := alice.ListMembers(bg)
	if err != nil || len(members) != 1 || members[0].Recipient == attacker.PublicKey {
		t.Fatalf("members: %+v %v", members, err)
	}
	// The ciphertext alice just wrote cannot be opened with the attacker's key.
	read, err := s.readResource(bg, s.resource("default"), nil, true)
	if err != nil {
		t.Fatal(err)
	}
	ciphertext, err := storage.ReadPayload(bg, alice.Storage, storage.KindState, read.heads[0].Scope(), read.heads[0].Digest, storage.MaxPayloadBytes)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := age.Decrypt(ciphertext, attacker.Identity); err == nil {
		t.Fatal("injected recipient can decrypt")
	}
}

// A fake secret is a state somebody else made up. Without a member's signature
// it is skipped, and it does not stop the real secrets from being read or written.
func TestFakeSecretRejected(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	attacker := newDevice(t, alice)
	requestJoin(t, attacker)
	members, _ := alice.ListMembers(bg)
	s, err := alice.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ws := mustWorkspace(t, alice)
	resource := s.resource("default")
	payload := sealFor(t, alice.Storage, attacker, ws, resource, s.head.Digest, encodeSecrets(map[string]string{"KEY": "evil"}), members[0].Recipient)
	forged := payload.ciphertext
	t.Run("unsigned state", func(t *testing.T) {
		junk := []byte("not a signed state")
		if err := alice.Storage.Publish(bg, storage.Object{Kind: storage.KindState, Scope: storage.StateScope(ws, resource), Rev: digest.FromBytes(junk), Head: junk, Payload: forged}); err != nil {
			t.Fatal(err)
		}
		if got, err := alice.ListSecrets(bg, "default"); err != nil || got["KEY"] != "v1" {
			t.Fatalf("unsigned state changed the secrets: %v %v", got, err)
		}
	})
	// Naming a Control the verified DAG does not hold used to be reported as a
	// rollback before the signature was checked, blocking the environment.
	t.Run("unsigned state naming an unknown control", func(t *testing.T) {
		st := wsp.State{Workspace: ws, Resource: resource, Parents: []digest.Digest{revisionsOf(t, alice, "default")[0]},
			Control: digest.FromString("no such control"), Ciphertext: digest.FromBytes(forged), Keys: payload.keys, Author: s.self()}
		enc, err := cbor.CoreDetEncOptions().EncMode()
		if err != nil {
			t.Fatal(err)
		}
		body, err := enc.Marshal(st)
		if err != nil {
			t.Fatal(err)
		}
		blob, err := wsp.Signed{Body: body, Signature: []byte("forged")}.Encode()
		if err != nil {
			t.Fatal(err)
		}
		if err := alice.Storage.Publish(bg, storage.Object{Kind: storage.KindState, Scope: st.Scope(), Rev: digest.FromBytes(blob), Head: blob, Payload: forged}); err != nil {
			t.Fatal(err)
		}
		if got, err := alice.ListSecrets(bg, "default"); err != nil || got["KEY"] != "v1" {
			t.Fatalf("state naming an unknown control blocked reads: %v %v", got, err)
		}
		if err := alice.AddSecret(bg, Env("default"), "BESIDE_UNKNOWN_CONTROL", "ok"); err != nil {
			t.Fatalf("state naming an unknown control blocked writes: %v", err)
		}
	})
	t.Run("state signed by a non-principal", func(t *testing.T) {
		publishRevision(t, alice.Storage, attacker, ws, resource, s.head.Digest, payload, revisionsOf(t, alice, "default")[0])
		if got, err := alice.ListSecrets(bg, "default"); err != nil || got["KEY"] != "v1" {
			t.Fatalf("outsider-signed state changed the secrets: %v %v", got, err)
		}
		if err := alice.AddSecret(bg, Env("default"), "X", "y"); err != nil {
			t.Fatalf("write beside a forged state: %v", err)
		}
		if got, err := alice.ListSecrets(bg, "default"); err != nil || got["KEY"] != "v1" || got["X"] != "y" {
			t.Fatalf("secrets: %v %v", got, err)
		}
	})
}

func TestRemovedMemberCannotWrite(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	bob := approved(t, alice)
	// Bob keeps a copy of his own authority from before the removal.
	bobsView, err := bob.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer bobsView.Close()
	bobsID := bobsView.self()
	if err := alice.RemoveMember(bg, string(bobsID)); err != nil {
		t.Fatal(err)
	}
	// Bob can no longer operate through the app.
	if err := bob.AddSecret(bg, Env("default"), "LATE", "x"); !apperr.Is(err, apperr.CodeNotMember) {
		t.Fatalf("removed member wrote: %v", err)
	}
	// And a revision he signs by hand, claiming the control he knew, is set
	// aside: it is not accepted as current and does not change what is read.
	cur, _ := alice.openSession(bg)
	defer cur.Close()
	ciphertext := sealFor(t, alice.Storage, bob, cur.workspace, cur.resource("default"), bobsView.head.Digest, encodeSecrets(map[string]string{"KEY": "bob"}), mustRecipient(t, alice))
	sv, err := cur.loadResource(bg, cur.resource("default"))
	if err != nil {
		t.Fatal(err)
	}
	publishRevision(t, alice.Storage, bob, cur.workspace, cur.resource("default"), bobsView.head.Digest, ciphertext, sv.Heads[0].Digest)
	got, err := alice.ListSecrets(bg, "default")
	if err != nil || got["KEY"] != "v1" {
		t.Fatalf("removed member's revision changed the secrets: %v %v", got, err)
	}
	// Alice writes on top of what she trusts, and keeps working.
	if err := alice.AddSecret(bg, Env("default"), "AFTER", "ok"); err != nil {
		t.Fatal(err)
	}
	// Re-admitting the same signing key must not revive the old-control
	// forgery that all remaining members already set aside.
	if _, err := bob.InitializeRepository(bg, InitOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := alice.ApproveMember(bg, string(bobsID), ""); err != nil {
		t.Fatal(err)
	}
	got, err = alice.ListSecrets(bg, "default")
	if err != nil || got["KEY"] != "v1" || got["AFTER"] != "ok" {
		t.Fatalf("readmission revived stale content: %v %v", got, err)
	}
	if err := bob.AddSecret(bg, Env("default"), "READMITTED", "fresh"); err != nil {
		t.Fatalf("fresh write after readmission: %v", err)
	}
}

func TestRemoveMemberReencryptsWithoutThem(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	bob := approved(t, alice)
	id := mustMember(t, alice, bob).DeviceID
	before, err := alice.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	oldRead, err := before.readResource(bg, before.resource("default"), nil, true)
	before.Close()
	if err != nil {
		t.Fatal(err)
	}
	if err := alice.RemoveMember(bg, id); err != nil {
		t.Fatal(err)
	}
	s, err := alice.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	read, err := s.readResource(bg, s.resource("default"), nil, true)
	if err != nil {
		t.Fatal(err)
	}
	// The data is not rewritten: only the key is replaced without bob.
	if len(read.heads) != 1 || read.heads[0].Digest != oldRead.heads[0].Digest {
		t.Fatalf("the removal rewrote the data: %+v", read.heads)
	}
	requireCurrentKey(t, alice, s.resource("default"), signing.DeviceID(id))
	if _, err := bob.ListSecrets(bg, "default"); !apperr.Is(err, apperr.CodeNotMember) {
		t.Fatalf("removed member still reads: %v", err)
	}
	// Removing again only finishes a re-encryption that stopped part way;
	// here nothing is left, so it publishes nothing.
	revs := revisionsOf(t, alice, "default")
	if err := alice.RemoveMember(bg, id); err != nil {
		t.Fatalf("removing twice: %v", err)
	}
	if got := revisionsOf(t, alice, "default"); len(got) != len(revs) {
		t.Fatalf("removing twice published: %d revisions, want %d", len(got), len(revs))
	}
}

func TestStateRollbackDetected(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	oldRevs := revisionsOf(t, alice, "default")
	if err := alice.EditSecret(bg, Env("default"), "KEY", "v2"); err != nil {
		t.Fatal(err)
	}
	if _, err := alice.ListSecrets(bg, "default"); err != nil { // accepts v2
		t.Fatal(err)
	}
	var newest digest.Digest
	for _, r := range revisionsOf(t, alice, "default") {
		if r != oldRevs[0] {
			newest = r
		}
	}
	// Storage serves the previous, genuinely signed state again.
	real := alice.Storage
	alice.Storage = hide(real, newest)
	if _, err := alice.ListSecrets(bg, "default"); !apperr.Is(err, apperr.CodeRollback) {
		t.Fatalf("old state accepted: %v", err)
	}
	if err := alice.AddSecret(bg, Env("default"), "N", "x"); !apperr.Is(err, apperr.CodeRollback) {
		t.Fatalf("write on top of a rolled-back state: %v", err)
	}
	// A device with no checkpoint cannot tell; that limitation is documented.
	fresh := newDevice(t, alice)
	fresh.Identities, fresh.DataDir, fresh.Storage = alice.Identities, t.TempDir(), alice.Storage
	if got, err := fresh.ListSecrets(bg, "default"); err != nil || got["KEY"] != "v1" {
		t.Fatalf("fresh client: %v %v", got, err)
	}
}

func TestControlRollbackDetected(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	bob := newDevice(t, alice)
	res := requestJoin(t, bob)
	if err := alice.ApproveMember(bg, res.DeviceID, ""); err != nil {
		t.Fatal(err)
	}
	cur, err := alice.openControl(bg)
	if err != nil {
		t.Fatal(err)
	}
	// Storage hides the approval.
	real := alice.Storage
	alice.Storage = hide(real, cur.head.Digest)
	if _, err := alice.ListSecrets(bg, "default"); !apperr.Is(err, apperr.CodeRollback) {
		t.Fatalf("old control accepted: %v", err)
	}
	if _, err := alice.ListMembers(bg); !apperr.Is(err, apperr.CodeRollback) {
		t.Fatalf("old control listed: %v", err)
	}
}

func TestBootstrapRequiresTrustedGenesis(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	bob := newDevice(t, alice)
	cfg, _ := bob.loadProject()
	cfg.ControlGenesis = ""
	if err := config.SaveProjectTo(bob.RepositoryDir, cfg); err != nil {
		t.Fatal(err)
	}
	// WorkspaceID alone is not enough to join, and a workspace that is already
	// there is never adopted on faith.
	if _, err := bob.InitializeRepository(bg, InitOptions{}); !apperr.Is(err, apperr.CodeIncompatibleStorage) {
		t.Fatalf("joined without a genesis: %v", err)
	}
	// A genesis storage does not hold is not trusted.
	cfg.ControlGenesis = "sha256:" + string(bytes.Repeat([]byte("0"), 64))
	if err := config.SaveProjectTo(bob.RepositoryDir, cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := bob.InitializeRepository(bg, InitOptions{}); !apperr.Is(err, apperr.CodeIncompatibleStorage) {
		t.Fatalf("joined with a wrong genesis: %v", err)
	}
}

func TestIncompatibleStorageRejected(t *testing.T) {
	t.Parallel()
	t.Run("storage already holds a workspace", func(t *testing.T) {
		alice := newAlice(t)
		other := &App{Storage: alice.Storage, Identities: &apptest.Identities{}, DataDir: t.TempDir()}
		prepareApp(t, other, "default")
		if _, err := other.InitializeRepository(bg, InitOptions{}); !apperr.Is(err, apperr.CodeIncompatibleStorage) {
			t.Fatalf("a workspace without a trusted genesis was adopted: %v", err)
		}
	})
	t.Run("genesis expected but storage empty", func(t *testing.T) {
		alice := newAlice(t)
		other := &App{DataDir: t.TempDir(), Storage: newMemRegistry(), Identities: &apptest.Identities{}, RepositoryDir: alice.RepositoryDir}
		if _, err := other.InitializeRepository(bg, InitOptions{}); !apperr.Is(err, apperr.CodeIncompatibleStorage) {
			t.Fatalf("trust root silently replaced: %v", err)
		}
	})
}

func TestSigningKeyIsNotStoredInWorkspaceStorage(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	ws := mustWorkspace(t, alice)
	signer, err := loadSigner(alice, ws)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = signer.Close() }()
	if alice.selfDevice(ws) != signer.Public().DeviceID() {
		t.Fatal("device id mismatch")
	}
	// Storage holds only public material: the control lists the public key and
	// the age recipient, and neither equals the other key's material.
	s, _ := alice.openSession(bg)
	defer s.Close()
	p, _ := s.head.Principal(signer.Public().DeviceID())
	if p.Recipient == string(p.Signing.Bytes) {
		t.Fatal("encryption and signing keys are the same")
	}
}

func TestHistoryByARemovedMemberCanBeDiffedAndRestored(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	bob := approved(t, alice)
	if err := bob.AddSecret(bg, Env("default"), "BOB", "from bob"); err != nil {
		t.Fatal(err)
	}
	if err := alice.RemoveMember(bg, mustMember(t, alice, bob).DeviceID); err != nil {
		t.Fatal(err)
	}
	entries, err := alice.ListHistory(bg, "default")
	if err != nil || len(entries) < 2 {
		t.Fatalf("history: %+v %v", entries, err)
	}
	// The newest entry is bob's write; the re-encryption after the removal repeats it.
	diff, err := alice.DiffHistory(bg, "default", len(entries)-1, len(entries))
	if err != nil {
		t.Fatalf("diff across a removed member's revision: %v", err)
	}
	if len(diff.Added) != 1 || diff.Added[0] != "BOB" {
		t.Fatalf("diff = %+v", diff)
	}
	if err := alice.RestoreHistory(bg, "default", len(entries)); err != nil {
		t.Fatalf("restore a removed member's revision: %v", err)
	}
	got, err := alice.ListSecrets(bg, "default")
	if err != nil || got["BOB"] != "from bob" {
		t.Fatalf("restored secrets: %v %v", got, err)
	}
	// The removed member cannot read anything any more.
	if _, err := bob.ListSecrets(bg, "default"); !apperr.Is(err, apperr.CodeNotMember) {
		t.Fatalf("removed member: %v", err)
	}
}

// If an admin changes the members while a write is in flight, the write must
// restart on the new list instead of encrypting for the old one.
func TestWriteRestartsWhenTheMembersChangeMidway(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	base := alice.Storage
	extra := extraPrincipal(t)
	moved := false
	alice.Storage = storagetest.Wrap(base, storagetest.Hooks{
		Discover: func(ctx context.Context, next storage.Store, kind storage.Kind, scope string) ([]digest.Digest, error) {
			if kind == storage.KindState && !moved {
				moved = true
				s, err := (&App{DataDir: t.TempDir(), Storage: base, Identities: alice.Identities, RepositoryDir: alice.RepositoryDir}).openSession(ctx)
				if err != nil {
					t.Error(err)
				} else {
					defer s.Close()
					if _, err := wsp.UpdateControl(ctx, base, s.view, s.signer, func(c *wsp.Control) error {
						admitEntry(c, extra)
						return nil
					}); err != nil {
						t.Error(err)
					}
				}
			}
			return next.Discover(ctx, kind, scope)
		},
	})
	if err := alice.AddSecret(bg, Env("default"), "NEW", "value"); err != nil {
		t.Fatal(err)
	}
	s, err := alice.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	read, err := s.readResource(bg, s.resource("default"), nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if !moved || s.head.Height != 1 || read.heads[0].Control != s.head.Digest {
		t.Fatalf("moved=%v head=%d state written under %s: it still used the old member list", moved, s.head.Height, read.heads[0].Control)
	}
}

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

// Members that keep changing exhaust the write's retries. That used to leave
// as an unclassified internal error; it is a conflict the caller can retry.
func TestWriteGivesUpWithAConflictWhenTheMembersKeepChanging(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	base := alice.Storage
	alice.Storage = storagetest.Wrap(base, storagetest.Hooks{
		Discover: func(ctx context.Context, next storage.Store, kind storage.Kind, scope string) ([]digest.Digest, error) {
			if kind == storage.KindState {
				s, err := (&App{DataDir: t.TempDir(), Storage: base, Identities: alice.Identities, RepositoryDir: alice.RepositoryDir}).openSession(ctx)
				if err != nil {
					t.Error(err)
				} else {
					defer s.Close()
					extra := extraPrincipal(t)
					if _, err := wsp.UpdateControl(ctx, base, s.view, s.signer, func(c *wsp.Control) error {
						admitEntry(c, extra)
						return nil
					}); err != nil {
						t.Error(err)
					}
				}
			}
			return next.Discover(ctx, kind, scope)
		},
	})
	err := alice.AddSecret(bg, Env("default"), "NEW", "value")
	if !apperr.Is(err, apperr.CodeConflict) || !errors.Is(err, errControlMoved) {
		t.Fatalf("members kept changing: %v", err)
	}
}
