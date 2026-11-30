package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/apperr"
)

// A device that never saw the repository joins with nothing but an invite
// code: it writes the same enbu.toml, then asks to join as usual.
func TestJoinWithInviteCode(t *testing.T) {
	alice := newEmptyAlice(t)
	code, err := alice.InviteCode()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(code, invitePrefix) || strings.ContainsAny(code, " \n") {
		t.Fatalf("code = %q", code)
	}
	bob := newDevice(t, alice)
	if err := os.Remove(filepath.Join(bob.RepositoryDir, "enbu.toml")); err != nil {
		t.Fatal(err)
	}
	// Chat apps wrap long lines.
	if err := bob.AcceptInvite(" " + code[:20] + "\n" + code[20:] + " "); err != nil {
		t.Fatal(err)
	}
	want, _ := alice.loadProject()
	got, err := bob.loadProject()
	if err != nil {
		t.Fatal(err)
	}
	if got.WorkspaceID != want.WorkspaceID || got.ControlGenesis != want.ControlGenesis || got.Storage != want.Storage || got.Resource("") != want.Resource("") {
		t.Fatalf("enbu.toml = %+v, want %+v", got, want)
	}
	result, err := bob.InitializeRepository(bg, InitOptions{})
	if err != nil || !result.Pending || result.Founded {
		t.Fatalf("join = %+v, %v", result, err)
	}
	// The same invite again is fine.
	if err := bob.AcceptInvite(code); err != nil {
		t.Fatal(err)
	}
}

// A folder of the same workspace follows the invite's storage, which may
// have moved since the folder was set up.
func TestInviteIntoTheSameWorkspaceFollowsItsStorage(t *testing.T) {
	alice := newEmptyAlice(t)
	code, err := alice.InviteCode()
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := alice.loadProject()
	if err != nil {
		t.Fatal(err)
	}
	cfg.Storage.URL = "oci://old.example/team"
	if err := alice.saveProject(cfg); err != nil {
		t.Fatal(err)
	}
	invite, err := ParseInviteCode(code)
	if err != nil {
		t.Fatal(err)
	}
	if err := alice.AcceptInvite(code); err != nil {
		t.Fatal(err)
	}
	got, err := alice.loadProject()
	if err != nil || got.Storage != invite.Storage {
		t.Fatalf("after the invite: storage %+v %v", got.Storage, err)
	}
}

func TestInviteCodeRefusesAnotherWorkspaceFolder(t *testing.T) {
	alice := newEmptyAlice(t)
	code, err := alice.InviteCode()
	if err != nil {
		t.Fatal(err)
	}
	other := newEmptyAlice(t)
	if err := other.AcceptInvite(code); !apperr.Is(err, apperr.CodeInviteOtherWorkspace) {
		t.Fatalf("accepted into another workspace: %v", err)
	}
}

func TestParseInviteCodeRefusesGarbage(t *testing.T) {
	alice := newEmptyAlice(t)
	code, err := alice.InviteCode()
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "hello", invitePrefix, invitePrefix + "!!!", code[:len(code)-8], "enbu2-" + code[len(invitePrefix):]} {
		if _, err := ParseInviteCode(bad); !apperr.Is(err, apperr.CodeInviteInvalid) {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

func TestInviteCodeNeedsAFoundedWorkspace(t *testing.T) {
	a := &App{RepositoryDir: t.TempDir(), CheckpointDir: t.TempDir()}
	if _, err := a.InviteCode(); err == nil {
		t.Fatal("invite without a workspace")
	}
}
