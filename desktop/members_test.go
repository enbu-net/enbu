package desktop

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/clock"
	"github.com/enbu-net/enbu/pkg/storage/local"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/app/apptest"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/storage"
)

// membersFixture is a workspace on local storage with one founder (alice) and a
// second device (bob) that shares her enbu.toml, as it would through the repository.
type membersFixture struct {
	alice, bob *Service
	store      storage.Store
	workspace  string
	bobDevice  string
}

func newMembersFixture(t *testing.T) *membersFixture {
	t.Helper()
	storageDir := t.TempDir()
	cfg := config.NewProject()
	cfg.Storage = "local:///" + strings.TrimPrefix(filepath.ToSlash(storageDir), "/")
	newService := func(dir string) (*Service, *app.App) {
		if err := config.SaveProjectTo(dir, cfg); err != nil {
			t.Fatal(err)
		}
		a := newTestApp(t)
		a.RepositoryDir = dir // for tests that call the app directly
		s := NewService(a)
		s.repoPath = dir
		return s, a
	}
	ctx := context.Background()
	aliceDir := t.TempDir()
	alice, aliceApp := newService(aliceDir)
	store := local.New(storageDir)
	if err := apptest.Control(ctx, store, aliceDir, aliceApp.Identities); err != nil {
		t.Fatal(err)
	}
	// The repository now carries the trusted genesis; bob receives it with enbu.toml.
	shared, err := os.ReadFile(filepath.Join(aliceDir, "enbu.toml"))
	if err != nil {
		t.Fatal(err)
	}
	bobDir := t.TempDir()
	bob, bobApp := newService(bobDir)
	if err := os.WriteFile(filepath.Join(bobDir, "enbu.toml"), shared, 0o644); err != nil {
		t.Fatal(err)
	}
	device, err := apptest.JoinRequest(ctx, store, cfg.WorkspaceID, bobApp.Identities, clock.New())
	if err != nil {
		t.Fatal(err)
	}
	return &membersFixture{alice: alice, bob: bob, store: store, workspace: cfg.WorkspaceID, bobDevice: device}
}

// another asks to join with a fresh device, the way a third person would.
func (f *membersFixture) another(t *testing.T) string {
	t.Helper()
	id, err := apptest.JoinRequest(context.Background(), f.store, f.workspace, &apptest.Identities{}, clock.New())
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestMembersApprovalFlow(t *testing.T) {
	t.Parallel()
	f := newMembersFixture(t)
	requests, err := f.alice.ListJoinRequests()
	if err != nil || len(requests) != 1 || requests[0].DeviceID != f.bobDevice || requests[0].Fingerprint != signing.DeviceID(f.bobDevice).Fingerprint() {
		t.Fatalf("requests: %+v %v", requests, err)
	}
	if err := f.alice.ApproveMember(f.bobDevice, ""); err != nil {
		t.Fatal(err)
	}
	// The request was consumed by the approval.
	if requests, err = f.alice.ListJoinRequests(); err != nil || len(requests) != 0 {
		t.Fatalf("requests after approval: %+v %v", requests, err)
	}
	members, err := f.alice.ListMembers()
	if err != nil || len(members) != 2 {
		t.Fatalf("members: %+v %v", members, err)
	}
	var self, admins int
	for _, m := range members {
		if m.Self {
			self++
		}
		if m.ManagesMembers {
			admins++
		}
	}
	if self != 1 || admins != 1 {
		t.Fatalf("flags: %+v", members)
	}
	if err := f.alice.RemoveMember(f.bobDevice); err != nil {
		t.Fatal(err)
	}
	if members, _ = f.alice.ListMembers(); len(members) != 1 {
		t.Fatalf("after removal: %+v", members)
	}
}

func TestApprovingAnUnknownOrMalformedDeviceFails(t *testing.T) {
	t.Parallel()
	f := newMembersFixture(t)
	// A parent's cleanup runs after its parallel subtests end.
	t.Cleanup(func() {
		if members, err := f.alice.ListMembers(); len(members) != 1 {
			t.Errorf("membership changed: %+v %v", members, err)
		}
	})
	for name, id := range map[string]string{
		"never asked": strings.Repeat("a", 64),
		"empty":       "",
		"too short":   "abcd",
		"not hex":     strings.Repeat("z", 64),
		"upper case":  strings.Repeat("A", 64),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if err := f.alice.ApproveMember(id, ""); err == nil {
				t.Fatalf("approved %q", id)
			}
		})
	}
}

func TestRemovingTheLastAdminOrAStrangerFails(t *testing.T) {
	t.Parallel()
	f := newMembersFixture(t)
	members, err := f.alice.ListMembers()
	if err != nil || len(members) != 1 {
		t.Fatalf("members: %+v %v", members, err)
	}
	if err := f.alice.RemoveMember(members[0].DeviceID); !apperr.Is(err, apperr.CodeInvalidArgument) {
		t.Fatalf("removing the last admin: %v", err)
	}
	if err := f.alice.RemoveMember(strings.Repeat("b", 64)); !apperr.Is(err, apperr.CodeInvalidArgument) {
		t.Fatalf("removing a stranger: %v", err)
	}
	if err := f.alice.RemoveMember(""); err == nil {
		t.Fatal("removed an empty device id")
	}
}

func TestOnlyAnAdminCanChangeMembers(t *testing.T) {
	t.Parallel()
	f := newMembersFixture(t)
	if err := f.alice.ApproveMember(f.bobDevice, ""); err != nil {
		t.Fatal(err)
	}
	carol := f.another(t)
	// Bob is a member, not an admin.
	if err := f.bob.ApproveMember(carol, ""); !apperr.Is(err, apperr.CodeAccessDenied) {
		t.Fatalf("a member approved a device: %v", err)
	}
	if err := f.bob.RemoveMember(f.bobDevice); !apperr.Is(err, apperr.CodeAccessDenied) {
		t.Fatalf("a member removed a device: %v", err)
	}
	members, err := f.alice.ListMembers()
	if err != nil || len(members) != 2 {
		t.Fatalf("members: %+v %v", members, err)
	}
	// Bob still sees the list; only changing it needs the admin right.
	if seen, err := f.bob.ListMembers(); err != nil || len(seen) != 2 {
		t.Fatalf("a member cannot see the members: %+v %v", seen, err)
	}
}

// shown is what the frontend sends with a change on s's screen of env ("" is
// the current one): the repository and the environment as it read them.
func shown(t *testing.T, s *Service, env string) (string, app.EnvironmentTarget) {
	t.Helper()
	cfg, err := config.LoadProjectFrom(s.repoPath)
	if err != nil {
		t.Fatal(err)
	}
	envs, err := s.ListEnvironments()
	if err != nil {
		t.Fatal(err)
	}
	target := app.EnvironmentTarget{WorkspaceID: cfg.WorkspaceID, Environment: env}
	for _, e := range envs {
		if e.Name == env || env == "" && e.IsCurrent {
			target.Environment, target.Incarnation = e.Name, e.Incarnation
		}
	}
	return s.repoPath, target
}

func addShown(t *testing.T, s *Service, env, key, value string) error {
	t.Helper()
	repo, target := shown(t, s, env)
	return s.AddVariable(repo, target, "", key, value)
}

func editShown(t *testing.T, s *Service, env, key, value string) error {
	t.Helper()
	repo, target := shown(t, s, env)
	return s.EditVariable(repo, target, "", key, value)
}

func TestMembersRejectAndDeleteOldRequests(t *testing.T) {
	t.Parallel()
	f := newMembersFixture(t)
	if n, err := f.alice.DeleteOldJoinRequests(0); err != nil || n != 0 {
		t.Fatalf("deleted %d recent requests: %v", n, err)
	}
	if n, err := f.alice.RejectJoinRequest(f.bobDevice); err != nil || n != 1 {
		t.Fatalf("rejected %d: %v", n, err)
	}
	if requests, err := f.alice.ListJoinRequests(); err != nil || len(requests) != 0 {
		t.Fatalf("requests after rejecting: %+v %v", requests, err)
	}
	if _, err := f.alice.RejectJoinRequest(f.bobDevice); !apperr.Is(err, apperr.CodeInvalidArgument) {
		t.Fatalf("rejecting again: %v", err)
	}
}

func TestControlUsageAndRefound(t *testing.T) {
	t.Parallel()
	f := newMembersFixture(t)
	usage, err := f.alice.ControlUsage()
	if err != nil || usage.Controls != 1 || usage.NearLimit {
		t.Fatalf("usage = %+v, %v", usage, err)
	}
	result, err := f.alice.RefoundWorkspace("")
	if err != nil || result.Carried != 0 || result.Storage == "" {
		t.Fatalf("refound = %+v, %v", result, err)
	}
	if usage, err = f.alice.ControlUsage(); err != nil || usage.Controls != 1 {
		t.Fatalf("usage after founding again = %+v, %v", usage, err)
	}
}
