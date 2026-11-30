package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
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

// A folder of the same workspace keeps the environments it lists, whatever
// the invite lists, and follows the invite's storage.
func TestInviteIntoTheSameWorkspaceKeepsItsEnvironments(t *testing.T) {
	alice := newEmptyAlice(t)
	code, err := alice.InviteCode()
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := alice.loadProject()
	if err != nil {
		t.Fatal(err)
	}
	cfg.Environments = map[string]config.EnvironmentConfig{"local": {Incarnation: "11111111-1111-4111-8111-111111111112"}}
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
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := got.Environments["local"]; !ok || got.Storage != invite.Storage {
		t.Fatalf("after the invite: environments %v, storage %+v", got.Environments, got.Storage)
	}
}

func TestInviteCodeRefusesAnotherWorkspaceFolder(t *testing.T) {
	alice := newEmptyAlice(t)
	code, err := alice.InviteCode()
	if err != nil {
		t.Fatal(err)
	}
	other := newEmptyAlice(t)
	cfg, err := other.loadProject()
	if err != nil {
		t.Fatal(err)
	}
	cfg.WorkspaceID = "22222222-2222-4222-8222-222222222222"
	if err := other.saveProject(cfg); err != nil {
		t.Fatal(err)
	}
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

// An invite naming another trust root for a workspace this device trusts is
// refused before it writes anything; a device that trusts none takes it, and
// InitializeRepository decides as on any first join.
func TestInviteWithAnotherTrustRootIsRefusedWhenPinned(t *testing.T) {
	alice := newEmptyAlice(t)
	cfg, err := alice.loadProject()
	if err != nil {
		t.Fatal(err)
	}
	real := *cfg
	forgedCfg := *cfg
	forgedCfg.ControlGenesis = "sha256:" + strings.Repeat("ab", 32)
	if err := alice.saveProject(&forgedCfg); err != nil {
		t.Fatal(err)
	}
	forged, err := alice.InviteCode()
	if err != nil {
		t.Fatal(err)
	}
	if err := alice.saveProject(&real); err != nil {
		t.Fatal(err)
	}
	if err := alice.AcceptInvite(forged); !apperr.Is(err, apperr.CodeTrustRootChanged) {
		t.Fatalf("forged trust root: %v", err)
	}
	if got, _ := alice.loadProject(); got.ControlGenesis != real.ControlGenesis {
		t.Fatalf("a refused invite rewrote enbu.toml: %s", got.ControlGenesis)
	}
	bob := newDevice(t, alice)
	if err := bob.AcceptInvite(forged); err != nil {
		t.Fatalf("a device that trusts nothing yet: %v", err)
	}
	if got, _ := bob.loadProject(); got.ControlGenesis != forgedCfg.ControlGenesis {
		t.Fatalf("enbu.toml = %s", got.ControlGenesis)
	}
}

// A folder whose enbu.toml cannot be read is not another workspace.
func TestInviteIntoAnUnreadableConfigIsNotAnotherWorkspace(t *testing.T) {
	alice := newEmptyAlice(t)
	code, err := alice.InviteCode()
	if err != nil {
		t.Fatal(err)
	}
	bob := newDevice(t, alice)
	if err := os.WriteFile(filepath.Join(bob.RepositoryDir, "enbu.toml"), []byte("not = [toml"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := bob.AcceptInvite(code); err == nil || apperr.Is(err, apperr.CodeInviteOtherWorkspace) {
		t.Fatalf("unreadable enbu.toml: %v", err)
	}
}
