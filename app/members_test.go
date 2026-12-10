package app

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	apptest "github.com/enbu-net/enbu/app/apptest"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/environment"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

// approved returns a device that asked to join and has been approved by alice.
func approved(t *testing.T, alice *App) *App {
	t.Helper()
	bob := newDevice(t, alice)
	if err := alice.ApproveMember(bg, requestJoin(t, bob).DeviceID, ""); err != nil {
		t.Fatal(err)
	}
	return bob
}

func mustMember(t *testing.T, observer, who *App) MemberInfo {
	t.Helper()
	ws, _ := who.WorkspaceID()
	want := who.selfDevice(context.Background(), ws)
	members, err := observer.ListMembers(bg)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range members {
		if m.DeviceID == string(want) {
			return m
		}
	}
	t.Fatalf("%s is not a member", want)
	return MemberInfo{}
}

func mustRecipient(t *testing.T, a *App) string {
	t.Helper()
	m, err := a.ListMembers(bg)
	if err != nil || len(m) == 0 {
		t.Fatal(err)
	}
	return m[0].Recipient
}

func TestMemberCannotApprove(t *testing.T) {
	t.Parallel()
	alice := newEmptyAlice(t)
	bob := approved(t, alice)
	carol := newDevice(t, alice)
	res := requestJoin(t, carol)
	if err := bob.ApproveMember(bg, res.DeviceID, ""); !apperr.Is(err, apperr.CodeAccessDenied) {
		t.Fatalf("member approved a device: %v", err)
	}
	if err := alice.SetRole(bg, mustMember(t, alice, bob).DeviceID, "admin", "", true); err != nil {
		t.Fatal(err)
	}
	if err := bob.ApproveMember(bg, res.DeviceID, ""); err != nil {
		t.Fatalf("promoted admin could not approve: %v", err)
	}
}

// A request carries no authority. Anything in the request namespace that is not
// a validly self-signed request of this workspace is only noise.
func TestForgedJoinRequestsAreIgnored(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	mallory, victim := newDevice(t, alice), newDevice(t, alice)
	mRes := requestJoin(t, mallory)
	ws := mustWorkspace(t, alice)

	// Mallory's request body under the victim's signature, garbage, and a
	// request for another workspace.
	plant := func(blob []byte) {
		t.Helper()
		if _, err := wsp.PublishJoinRequest(bg, alice.Storage, blob); err != nil {
			t.Fatal(err)
		}
	}
	plant([]byte("garbage"))
	vs, err := createSigner(victim, ws)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = vs.Close() }()
	id, _, _, err := victim.Identities.Create(context.Background(), ws)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = id.Close() }()
	other, err := wsp.NewJoinRequest("0192f3a0-7c1e-7a55-9d3c-000000000000", "", id.Identity.Recipient().String(), "", time.Now(), vs)
	if err != nil {
		t.Fatal(err)
	}
	plant(other)
	good, err := wsp.NewJoinRequest(ws, "", id.Identity.Recipient().String(), "", time.Now(), vs)
	if err != nil {
		t.Fatal(err)
	}
	signed, _ := wsp.DecodeSigned(good)
	ms, _ := loadSigner(mallory, ws)
	defer func() { _ = ms.Close() }()
	forgedSig, _ := ms.Sign(signing.DomainJoin, signed.Body)
	forged, _ := wsp.Signed{Body: signed.Body, Signature: forgedSig}.Encode()
	plant(forged)

	reqs, err := alice.ListJoinRequests(bg)
	if err != nil {
		t.Fatal(err)
	}
	if len(reqs) != 1 || reqs[0].DeviceID != mRes.DeviceID {
		t.Fatalf("forged requests listed: %+v", reqs)
	}
	if err := alice.ApproveMember(bg, string(vs.Public().DeviceID()), ""); !apperr.Is(err, apperr.CodeInvalidArgument) {
		t.Fatalf("approved a device whose only request was forged: %v", err)
	}
}

func TestForgedControlIgnored(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	mallory := newDevice(t, alice)
	requestJoin(t, mallory)
	ms, _ := loadSigner(mallory, mustWorkspace(t, mallory))
	defer func() { _ = ms.Close() }()
	s, _ := alice.openSession(bg)
	defer s.Close()
	self := wsp.Principal{ID: ms.Public().DeviceID(), Signing: ms.Public(), Recipient: mustRecipient(t, alice)}
	forged, err := wsp.SignControl(&s.head.Control, wsp.Control{Workspace: s.workspace, Parents: []digest.Digest{s.head.Digest}, Height: s.head.Height + 1, Author: self.ID,
		Policy: s.head.Policy, Bindings: append(append([]wsp.Binding{}, s.head.Bindings...), wsp.Binding{Device: self.ID, Role: "admin"}),
		Principals: append(append([]wsp.Principal{}, s.head.Principals...), self)}, ms)
	if err != nil {
		t.Fatal(err)
	}
	if err := alice.Storage.Publish(bg, storage.Object{Kind: storage.KindControl, Rev: digest.SHA384.FromBytes(forged), Head: forged}); err != nil {
		t.Fatal(err)
	}
	members, err := alice.ListMembers(bg)
	if err != nil || len(members) != 1 {
		t.Fatalf("a forged control changed the members: %+v %v", members, err)
	}
}

func TestLastAdminCannotBeRemovedOrDemoted(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	id := mustMember(t, alice, alice).DeviceID
	if err := alice.SetRole(bg, id, "admin", "", false); !apperr.Is(err, apperr.CodeInvalidArgument) {
		t.Fatalf("demoting the last admin: %v", err)
	}
	if err := alice.RemoveMember(bg, id); !apperr.Is(err, apperr.CodeInvalidArgument) {
		t.Fatalf("removing the last admin: %v", err)
	}
	if members, err := alice.ListMembers(bg); err != nil || len(members) != 1 || !members[0].ManagesMembers {
		t.Fatalf("members changed: %+v %v", members, err)
	}
}

func TestMembershipChangeReportsIncompleteReencryption(t *testing.T) {
	t.Parallel()
	for _, op := range []string{"approve", "remove"} {
		t.Run(op, func(t *testing.T) {
			t.Parallel()

			alice := newAlice(t)
			var target string
			var bob *App
			if op == "approve" {
				bob = newDevice(t, alice)
				target = requestJoin(t, bob).DeviceID
			} else {
				target = mustMember(t, alice, approved(t, alice)).DeviceID
			}
			base := alice.Storage
			// The control may change, but writing any secret state fails.
			alice.Storage = failStatePublishes(base, nil)
			var err error
			if op == "approve" {
				err = alice.ApproveMember(bg, target, "")
			} else {
				err = alice.RemoveMember(bg, target)
			}
			if !apperr.Is(err, apperr.CodeReencryptIncomplete) {
				t.Fatalf("error = %v, want reencrypt_incomplete", err)
			}
			// The Control did change, which is why the caller must be told.
			alice.Storage = base
			members, lerr := alice.ListMembers(bg)
			if lerr != nil {
				t.Fatal(lerr)
			}
			want := 2
			if op == "remove" {
				want = 1
			}
			if len(members) != want {
				t.Fatalf("members = %d, want %d", len(members), want)
			}
			if bob != nil {
				// Bob may read now, but nobody has wrapped the key for him:
				// he is told so rather than shown an internal error.
				if _, err := bob.ListVariables(bg, "default", ""); !apperr.Is(err, apperr.CodeKeyNotShared) {
					t.Fatalf("reading before the key is shared: %v, want key_not_shared", err)
				}
				if err := bob.AddVariable(bg, Env("default"), "", "BOB", "1"); !apperr.Is(err, apperr.CodeKeyNotShared) {
					t.Fatalf("writing before the key is shared: %v, want key_not_shared", err)
				}
			}
			// Running the same change again finishes the job the error asked
			// for, and once nothing is left it publishes nothing.
			again := func() error {
				if op == "approve" {
					return alice.ApproveMember(bg, target, "")
				}
				return alice.RemoveMember(bg, target)
			}
			if err := again(); err != nil {
				t.Fatalf("running %s again: %v", op, err)
			}
			if !encryptedForCurrent(t, alice, "default") {
				t.Fatal("the environment is still encrypted for the old member list")
			}
			if bob != nil {
				if _, err := bob.ListVariables(bg, "default", ""); err != nil {
					t.Fatalf("approved member cannot read: %v", err)
				}
			}
			revs := revisionsOf(t, alice, "default")
			if err := again(); err != nil {
				t.Fatalf("running %s a third time: %v", op, err)
			}
			if got := revisionsOf(t, alice, "default"); len(got) != len(revs) {
				t.Fatalf("revisions = %d, want %d: nothing was left to re-encrypt", len(got), len(revs))
			}
		})
	}
}

func TestMemberChangeKeepsValidationCode(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	bob := approved(t, alice)
	id := mustMember(t, alice, bob).DeviceID
	// Approving a member again only finishes its re-encryption.
	revs := revisionsOf(t, alice, "default")
	if err := alice.ApproveMember(bg, id, ""); err != nil {
		t.Fatalf("approving an existing member: %v", err)
	}
	if got := revisionsOf(t, alice, "default"); len(got) != len(revs) {
		t.Fatalf("approving again published: %d revisions, want %d", len(got), len(revs))
	}
	if err := alice.RemoveMember(bg, strings.Repeat("0", 64)); !apperr.Is(err, apperr.CodeInvalidArgument) {
		t.Fatalf("removing a stranger: %v", err)
	}
}

// newEmptyAlice is a founder whose workspace holds no secrets, so membership
// changes have nothing to re-encrypt.
func newEmptyAlice(t *testing.T) *App {
	t.Helper()
	a := newTestApp(t, "owner", "repo", "default", mustKeyPair(t), nil)
	// A no-op when the workspace was initialized through the real flow.
	if err := apptest.Control(bg, a.Storage, a.RepositoryDir, a.Identities); err != nil {
		t.Fatal(err)
	}
	return a
}

func TestPendingRequestsAreNotCrowdedOutByExistingMembers(t *testing.T) {
	t.Parallel()
	alice := newEmptyAlice(t)
	// Two members whose requests are still in storage, then one genuinely pending device.
	approved(t, alice)
	approved(t, alice)
	pending := requestJoin(t, newDevice(t, alice))
	alice.Limits.JoinRequests = 1
	got, err := alice.ListJoinRequests(bg)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].DeviceID != pending.DeviceID {
		t.Fatalf("requests = %+v, want only %s", got, pending.DeviceID)
	}
}

func TestJoinRequestListIsCapped(t *testing.T) {
	t.Parallel()
	alice := newEmptyAlice(t)
	for range 3 {
		requestJoin(t, newDevice(t, alice))
	}
	alice.Limits.JoinRequests = 2
	got, err := alice.ListJoinRequests(bg)
	if err != nil || len(got) != 2 {
		t.Fatalf("requests = %d %v, want 2", len(got), err)
	}
}

func TestReencryptionTriesEveryEnvironment(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	if err := alice.CreateEnvironment(bg, "dev"); err != nil {
		t.Fatal(err)
	}
	cfg, err := alice.loadProject()
	if err != nil {
		t.Fatal(err)
	}
	dev := resourceOf(t, alice, "dev")
	if err := alice.AddVariable(bg, Env("dev"), "", "K", "v"); err != nil {
		t.Fatal(err)
	}
	device := requestJoin(t, newDevice(t, alice))
	base := alice.Storage
	attempted := map[string]int{}
	alice.Storage = failStatePublishes(base, attempted)
	err = alice.ApproveMember(bg, device.DeviceID, "")
	if !apperr.Is(err, apperr.CodeReencryptIncomplete) {
		t.Fatalf("error = %v", err)
	}
	// One environment failing must not stop the others from being attempted.
	if attempted[storage.StateScope(cfg.WorkspaceID, cfg.Resource("default"))] == 0 || attempted[storage.StateScope(cfg.WorkspaceID, dev)] == 0 {
		t.Fatalf("attempts per ref: %v", attempted)
	}
	for _, env := range []string{"default", "dev"} {
		if !strings.Contains(err.Error(), "re-encrypting "+env) {
			t.Fatalf("the error does not name %s: %v", env, err)
		}
	}
}

// A removed member's revision is still history: it is judged by the control it
// was written under, not by who is a member now. The removal takes it over even
// though the environment is missing from the admin's enbu.toml: re-encryption
// finds it in storage and publishes it again under the new member list.
func TestHistoricalStateOfARemovedAuthorStillVerifies(t *testing.T) {
	t.Parallel()
	alice := newEmptyAlice(t)
	bob := approved(t, alice)
	bs, err := bob.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer bs.Close()
	bobsEnv := "staging"
	bobsState, err := bs.writeState(bg, bs.resource(bobsEnv), map[string]string{"A": "by bob"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	bobsRev := bobsState.Digest
	if err := alice.RemoveMember(bg, mustMember(t, alice, bob).DeviceID); err != nil {
		t.Fatal(err)
	}
	as, err := alice.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer as.Close()
	read, err := as.readResource(bg, as.resource(bobsEnv), true)
	if err != nil || environment.Explode(read.content)["A"] != "by bob" || len(read.heads) != 1 || read.heads[0].Author != as.self() {
		t.Fatalf("the removal did not take over the environment: %+v %v", read, err)
	}
	sv, err := as.loadResource(bg, as.resource(bobsEnv))
	if err != nil || len(sv.States) != 2 || sv.States[bobsRev] == nil {
		t.Fatalf("history by a removed author: %v", err)
	}
	secrets, err := as.decrypt(bg, sv.States[bobsRev]) // alice could decrypt it: she was a recipient then
	if err != nil || secrets["A"] != "by bob" {
		t.Fatalf("secrets = %v %v", secrets, err)
	}
}

// Admin only manages membership; it is not a data permission, so the recipient
// set is unchanged and no secret needs rewriting.
func TestSetRoleDoesNotReencrypt(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	bob := approved(t, alice)
	id := mustMember(t, alice, bob).DeviceID
	base := alice.Storage
	secretWrites := 0
	alice.Storage = storagetest.Wrap(base, storagetest.Hooks{
		Publish: func(ctx context.Context, next storage.Store, o storage.Object) error {
			if o.Kind == storage.KindState {
				secretWrites++
			}
			return next.Publish(ctx, o)
		},
	})
	if err := alice.SetRole(bg, id, "admin", "", true); err != nil {
		t.Fatal(err)
	}
	if err := alice.SetRole(bg, id, "admin", "", false); err != nil {
		t.Fatal(err)
	}
	if secretWrites != 0 {
		t.Fatalf("changing the admin flag rewrote secrets %d times", secretWrites)
	}
}

// failStatePublishes lets Control and request objects through and fails every
// State publish, counting the attempts per scope into attempted when it is set.
func failStatePublishes(base storage.Store, attempted map[string]int) storage.Store {
	return storagetest.Wrap(base, storagetest.Hooks{
		Publish: func(ctx context.Context, next storage.Store, o storage.Object) error {
			if o.Kind != storage.KindState && o.Kind != storage.KindKeys {
				return next.Publish(ctx, o)
			}
			if attempted != nil {
				attempted[o.Scope]++
			}
			return errors.New("storage unavailable")
		},
	})
}

// encryptedForCurrent reports whether env has one head and a key wrapped for
// exactly the readers the current policy names.
func encryptedForCurrent(t *testing.T, a *App, env string) bool {
	t.Helper()
	s, err := a.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	read, err := s.readResource(bg, s.resource(env), true)
	if err != nil {
		t.Fatal(err)
	}
	current, err := s.keysCurrent(bg, s.resource(env))
	if err != nil {
		t.Fatal(err)
	}
	return len(read.heads) == 1 && current
}

// A member who cannot read an environment, because it was last written for
// an older member list, only needs someone to push: a push with no file
// changed re-encrypts it, and publishes nothing once it is up to date.
func TestPushWithNothingChangedReencryptsForCurrentMembers(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	bob := newDevice(t, alice)
	target := requestJoin(t, bob).DeviceID
	base := alice.Storage
	alice.Storage = failStatePublishes(base, nil)
	if err := alice.ApproveMember(bg, target, ""); !apperr.Is(err, apperr.CodeReencryptIncomplete) {
		t.Fatalf("error = %v, want reencrypt_incomplete", err)
	}
	alice.Storage = base
	// The key bundle for bob may have landed before the State publish failed,
	// and it chains the old key, so bob reading already is fine: what is left
	// is a head written for the old member list.
	if encryptedForCurrent(t, alice, "default") {
		t.Fatal("the failed re-encryption left the environment up to date")
	}

	result, err := alice.PushFiles(bg, Env("default"), PushOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Updated || len(result.Pushed) != 0 {
		t.Fatalf("result = %+v, want an update with no file pushed", result)
	}
	if got, err := bob.ListVariables(bg, "default", ""); err != nil || got["KEY"] != "v1" {
		t.Fatalf("bob reads %v, %v", got, err)
	}

	revs := revisionsOf(t, alice, "default")
	result, err = alice.PushFiles(bg, Env("default"), PushOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if result.Updated {
		t.Fatalf("result = %+v, want nothing to do", result)
	}
	if got := revisionsOf(t, alice, "default"); len(got) != len(revs) {
		t.Fatalf("revisions = %d, want %d", len(got), len(revs))
	}
}

// Running a removal again is for an admin only, and only for a device some
// Control listed.
func TestRemovingAgainNeedsAnAdmin(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	bob := approved(t, alice)
	carol := approved(t, alice)
	id := mustMember(t, alice, carol).DeviceID
	if err := alice.RemoveMember(bg, id); err != nil {
		t.Fatal(err)
	}
	if err := bob.RemoveMember(bg, id); !apperr.Is(err, apperr.CodeAccessDenied) {
		t.Fatalf("a member finishing a removal: %v", err)
	}
}

// Several role changes are one Control change, so they cannot fork the DAG
// against each other.
func TestSetRolesPublishesOneControl(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	bob := approved(t, alice)
	id := mustMember(t, alice, bob).DeviceID
	base := alice.Storage
	controls := 0
	alice.Storage = storagetest.Wrap(base, storagetest.Hooks{
		Publish: func(ctx context.Context, next storage.Store, o storage.Object) error {
			if o.Kind == storage.KindControl {
				controls++
			}
			return next.Publish(ctx, o)
		},
	})
	changes := []RoleChange{{Role: "admin", On: true}, {Role: "member", On: false}}
	if err := alice.SetRoles(bg, id, "", changes); err != nil {
		t.Fatal(err)
	}
	if controls != 1 {
		t.Fatalf("two role changes published %d Controls", controls)
	}
	var got []string
	for _, r := range mustMember(t, alice, bob).Roles {
		got = append(got, r.Role)
	}
	if !slices.Equal(got, []string{"admin"}) {
		t.Fatalf("roles = %v", got)
	}
	if err := alice.SetRoles(bg, id, "", nil); apperr.CodeOf(err) != apperr.CodeInvalidArgument {
		t.Fatalf("no change: %v", err)
	}
}
