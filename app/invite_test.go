package app

import (
	"bytes"
	"compress/flate"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/opencontainers/go-digest"
)

// A device that never saw the repository joins with nothing but an invite
// code: it writes the same enbu.toml, then asks to join as usual.
func TestJoinWithInviteCode(t *testing.T) {
	t.Parallel()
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
	if err := bob.AcceptInvite(bg, " "+code[:20]+"\n"+code[20:]+" "); err != nil {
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
	if err := bob.AcceptInvite(bg, code); err != nil {
		t.Fatal(err)
	}
}

// A folder of the same workspace follows the invite's storage, which may
// have moved since the folder was set up.
func TestInviteIntoTheSameWorkspaceFollowsItsStorage(t *testing.T) {
	t.Parallel()
	alice := newEmptyAlice(t)
	code, err := alice.InviteCode()
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := alice.loadProject()
	if err != nil {
		t.Fatal(err)
	}
	cfg.Storage = "oci://old.example/team"
	if err := alice.saveProject(cfg); err != nil {
		t.Fatal(err)
	}
	invite, err := ParseInviteCode(code)
	if err != nil {
		t.Fatal(err)
	}
	if err := alice.AcceptInvite(bg, code); err != nil {
		t.Fatal(err)
	}
	got, err := alice.loadProject()
	if err != nil || got.Storage != invite.Storage {
		t.Fatalf("after the invite: storage %+v %v", got.Storage, err)
	}
}

func TestInviteCodeRefusesAnotherWorkspaceFolder(t *testing.T) {
	t.Parallel()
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
	if err := other.AcceptInvite(bg, code); !apperr.Is(err, apperr.CodeInviteOtherWorkspace) {
		t.Fatalf("accepted into another workspace: %v", err)
	}
}

func TestParseInviteCodeRefusesGarbage(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
	a := &App{RepositoryDir: t.TempDir(), DataDir: t.TempDir()}
	if _, err := a.InviteCode(); err == nil {
		t.Fatal("invite without a workspace")
	}
}

// An invite naming another trust root for a workspace this device trusts is
// refused before it writes anything; a device that trusts none takes it, and
// InitializeRepository decides as on any first join.
func TestInviteWithAnotherTrustRootIsRefusedWhenPinned(t *testing.T) {
	t.Parallel()
	alice := newEmptyAlice(t)
	cfg, err := alice.loadProject()
	if err != nil {
		t.Fatal(err)
	}
	storeReal := *cfg
	forgedCfg := *cfg
	forgedCfg.ControlGenesis = "sha384:" + strings.Repeat("ab", 48)
	if err := alice.saveProject(&forgedCfg); err != nil {
		t.Fatal(err)
	}
	forged, err := alice.InviteCode()
	if err != nil {
		t.Fatal(err)
	}
	if err := alice.saveProject(&storeReal); err != nil {
		t.Fatal(err)
	}
	if err := alice.AcceptInvite(bg, forged); !apperr.Is(err, apperr.CodeTrustRootChanged) {
		t.Fatalf("forged trust root: %v", err)
	}
	if got, _ := alice.loadProject(); got.ControlGenesis != storeReal.ControlGenesis {
		t.Fatalf("a refused invite rewrote enbu.toml: %s", got.ControlGenesis)
	}
	bob := newDevice(t, alice)
	if err := bob.AcceptInvite(bg, forged); err != nil {
		t.Fatalf("a device that trusts nothing yet: %v", err)
	}
	if got, _ := bob.loadProject(); got.ControlGenesis != forgedCfg.ControlGenesis {
		t.Fatalf("enbu.toml = %s", got.ControlGenesis)
	}
}

// A folder whose enbu.toml cannot be read is not another workspace.
func TestInviteIntoAnUnreadableConfigIsNotAnotherWorkspace(t *testing.T) {
	t.Parallel()
	alice := newEmptyAlice(t)
	code, err := alice.InviteCode()
	if err != nil {
		t.Fatal(err)
	}
	bob := newDevice(t, alice)
	if err := os.WriteFile(filepath.Join(bob.RepositoryDir, "enbu.toml"), []byte("not = [toml"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := bob.AcceptInvite(bg, code); err == nil || apperr.Is(err, apperr.CodeInviteOtherWorkspace) {
		t.Fatalf("unreadable enbu.toml: %v", err)
	}
}

// An invite from before SHA-384 names a root that never verifies, so it is
// refused before it replaces a working enbu.toml.
func TestParseInviteCodeRefusesAnOlderRoot(t *testing.T) {
	t.Parallel()
	content := "version = 1\nworkspace_id = \"0b7c6e2a-8f43-4a7e-9a55-1c8f0e3d2b61\"\ncontrol_genesis = \"" + string(digest.SHA256.FromString("g")) + "\"\nstorage = \"oci://ghcr.io/owner/repo-enbu\"\n"
	var buf bytes.Buffer
	w, err := flate.NewWriter(&buf, flate.BestCompression)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte(content)); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := ParseInviteCode(invitePrefix + base64.RawURLEncoding.EncodeToString(buf.Bytes())); !apperr.Is(err, apperr.CodeInviteInvalid) {
		t.Fatalf("an older root was accepted: %v", err)
	}
}
