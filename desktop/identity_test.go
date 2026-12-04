package desktop

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/apperr"
)

func TestDesktopFilesAddPushStatusAndRemove(t *testing.T) {
	t.Parallel()
	f := newMembersFixture(t)
	envs, err := f.alice.ListEnvironments()
	if err != nil || len(envs) != 1 {
		t.Fatalf("listing environments: %v %v", envs, err)
	}
	target := app.EnvironmentTarget{WorkspaceID: f.workspace, Environment: "default", Incarnation: envs[0].Incarnation}
	content := base64.StdEncoding.EncodeToString([]byte("A=1\n"))
	for _, stale := range []struct {
		path   string
		target app.EnvironmentTarget
	}{
		{f.bob.repoPath, target},
		{f.alice.repoPath, app.EnvironmentTarget{WorkspaceID: "different", Environment: "default", Incarnation: target.Incarnation}},
		{f.alice.repoPath, app.EnvironmentTarget{WorkspaceID: f.workspace, Environment: "default", Incarnation: "replaced"}},
	} {
		if err := f.alice.AddFile(stale.path, stale.target, ".env", content); !apperr.Is(err, apperr.CodeConflict) {
			t.Fatalf("stale add: %v", err)
		}
		if _, err := f.alice.PushFiles(stale.path, stale.target, nil, false); !apperr.Is(err, apperr.CodeConflict) {
			t.Fatalf("stale push: %v", err)
		}
	}
	if err := f.alice.AddFile(f.alice.repoPath, target, ".env", "not base64!"); !apperr.Is(err, apperr.CodeInvalidArgument) {
		t.Fatalf("bad content: %v", err)
	}
	if err := f.alice.AddFile(f.alice.repoPath, target, ".env", content); err != nil {
		t.Fatal(err)
	}
	if _, err := f.alice.PullFiles("", false, []string{".env"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.alice.repoPath, ".env"), []byte("A=2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	status, err := f.alice.FileStatus("")
	if err != nil || len(status.Files) != 1 || status.Files[0].State != app.FileChanged {
		t.Fatalf("status = %+v %v", status, err)
	}
	pushed, err := f.alice.PushFiles(f.alice.repoPath, target, nil, false)
	if err != nil || len(pushed.Pushed) != 1 {
		t.Fatalf("push = %+v %v", pushed, err)
	}
	secrets, err := f.alice.ListVariables("", "")
	if err != nil || len(secrets.Files[0].Variables) != 1 || secrets.Files[0].Variables[0].Value != "2" {
		t.Fatalf("secrets = %+v %v", secrets, err)
	}
	if err := f.alice.RemoveFiles(f.alice.repoPath, target, []string{".env"}); err != nil {
		t.Fatal(err)
	}
	if status, err := f.alice.FileStatus(""); err != nil || len(status.Files) != 0 {
		t.Fatalf("status after remove = %+v %v", status, err)
	}
}

func TestGetWorkspaceRejectsAStaleRepository(t *testing.T) {
	t.Parallel()
	f := newMembersFixture(t)
	if _, err := f.alice.GetWorkspace(f.bob.repoPath); !apperr.Is(err, apperr.CodeConflict) {
		t.Fatalf("stale repository read: %v", err)
	}
	if err := addShown(t, f.alice, "default", "KEY", "value"); err != nil {
		t.Fatal(err)
	}
	snapshot, err := f.alice.GetWorkspace(f.alice.repoPath)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.WorkspaceID != f.workspace || len(snapshot.Environments) != 1 ||
		!snapshot.Environments[0].IsCurrent || snapshot.Environments[0].Name != snapshot.Variables.Environment ||
		len(snapshot.Variables.Files[0].Variables) != 1 || snapshot.Variables.Files[0].Variables[0].Key != "KEY" || snapshot.Conflicts != nil {
		t.Fatalf("inconsistent workspace snapshot: %+v", snapshot)
	}
}

func TestRestoreHistoryRejectsAStaleCheckoutOfTheSameWorkspace(t *testing.T) {
	t.Parallel()
	f := newMembersFixture(t)
	if err := addShown(t, f.alice, "default", "KEY", "before"); err != nil {
		t.Fatal(err)
	}
	if err := editShown(t, f.alice, "default", "KEY", "after"); err != nil {
		t.Fatal(err)
	}
	entries, err := f.alice.ListHistory("default")
	if err != nil || len(entries) != 2 {
		t.Fatalf("listing revisions: %+v, %v", entries, err)
	}
	envs, err := f.alice.ListEnvironments()
	if err != nil || len(envs) != 1 {
		t.Fatalf("listing environments: %+v, %v", envs, err)
	}
	target := app.EnvironmentTarget{WorkspaceID: f.workspace, Environment: "default", Incarnation: envs[0].Incarnation}
	if err := f.alice.RestoreHistory(f.bob.repoPath, target, entries[0].Tag); !apperr.Is(err, apperr.CodeConflict) {
		t.Fatalf("restore with a stale checkout: %v", err)
	}
	current, err := f.alice.ListVariables("default", "")
	if err != nil || len(current.Files[0].Variables) != 1 || current.Files[0].Variables[0].Value != "after" {
		t.Fatalf("current value after stale restore: %+v, %v", current, err)
	}
	if err := f.alice.RestoreHistory(f.alice.repoPath, target, entries[0].Tag); err != nil {
		t.Fatalf("restore with the selected checkout: %v", err)
	}
}

func TestSetRoleGrantsAndRevokesAdmin(t *testing.T) {
	t.Parallel()
	f := newMembersFixture(t)
	if err := f.alice.ApproveMember(f.bobDevice, ""); err != nil {
		t.Fatal(err)
	}
	if err := f.alice.SetRoles(f.bobDevice, "", []app.RoleChange{{Role: "admin", On: true}}); err != nil {
		t.Fatal(err)
	}
	if !isAdmin(t, f.alice, f.bobDevice) {
		t.Fatal("bob is not an admin after the grant")
	}
	if err := f.bob.SetRoles(f.bobDevice, "", []app.RoleChange{{Role: "admin"}}); err != nil {
		t.Fatal(err)
	}
	if isAdmin(t, f.alice, f.bobDevice) {
		t.Fatal("bob is still an admin after the revoke")
	}
	if err := f.bob.SetRoles(f.bobDevice, "", []app.RoleChange{{Role: "admin", On: true}}); !apperr.Is(err, apperr.CodeAccessDenied) {
		t.Fatalf("a member made itself an admin: %v", err)
	}
}

func isAdmin(t *testing.T, s *Service, device string) bool {
	t.Helper()
	members, err := s.ListMembers()
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range members {
		if m.DeviceID == device {
			return m.ManagesMembers
		}
	}
	t.Fatalf("%s is not a member", device)
	return false
}

func TestGetIdentityDescribesThisDevice(t *testing.T) {
	t.Parallel()
	f := newMembersFixture(t)
	info, err := f.alice.GetIdentity()
	if err != nil || info.Recipient == "" || info.Fingerprint == "" {
		t.Fatalf("identity: %+v %v", info, err)
	}
	members, err := f.alice.ListMembers()
	if err != nil || len(members) != 1 || members[0].Fingerprint != info.Fingerprint || !members[0].Self {
		t.Fatalf("members: %+v %v", members, err)
	}
}
