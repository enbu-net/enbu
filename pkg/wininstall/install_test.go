package wininstall

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/selfupdate"
)

// fakeSystem records what an installation writes to the registry and the
// Start menu.
type fakeSystem struct {
	entry       []Value
	hasEntry    bool
	protocol    string
	shortcuts   map[string]string
	failEntry   error
	failDelete  error
	deletedProt bool
}

func (f *fakeSystem) EntryVersion() (string, bool) {
	for _, v := range f.entry {
		if v.Name == "DisplayVersion" {
			return v.Text, f.hasEntry
		}
	}
	return "", f.hasEntry
}

func (f *fakeSystem) InstallLocation() (string, bool) {
	for _, v := range f.entry {
		if v.Name == "InstallLocation" {
			return v.Text, f.hasEntry
		}
	}
	return "", false
}

func (f *fakeSystem) WriteEntry(values []Value) error {
	if f.failEntry != nil {
		return f.failEntry
	}
	f.entry, f.hasEntry = values, true
	return nil
}

func (f *fakeSystem) DeleteEntry() error {
	if f.failDelete != nil {
		return f.failDelete
	}
	f.entry, f.hasEntry = nil, false
	return nil
}

func (f *fakeSystem) CreateShortcut(shortcut, target, _ string) error {
	if f.shortcuts == nil {
		f.shortcuts = map[string]string{}
	}
	f.shortcuts[shortcut] = target
	return os.WriteFile(shortcut, []byte(target), 0o600)
}

func (f *fakeSystem) ProtocolCommand() (string, bool) { return f.protocol, f.protocol != "" }

func (f *fakeSystem) DeleteProtocol() error {
	f.protocol, f.deletedProt = "", true
	return nil
}

func testLayout(t *testing.T) Layout {
	t.Helper()
	root := t.TempDir()
	programs := filepath.Join(root, "Programs")
	if err := os.MkdirAll(programs, 0o700); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "Local", "Programs", "enbu")
	return Layout{
		Dir:        dir,
		Executable: filepath.Join(dir, ExecutableName),
		Shortcut:   filepath.Join(programs, shortcutName),
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestInstallThenReinstall(t *testing.T) {
	t.Parallel()
	l := testLayout(t)
	sys := &fakeSystem{}
	if err := Install(sys, l, strings.NewReader("app v1"), "v1.0.0", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, l.Executable); got != "app v1" {
		t.Fatalf("installed app = %q", got)
	}
	if sys.shortcuts[l.Shortcut] != l.Executable {
		t.Fatalf("shortcut points at %q", sys.shortcuts[l.Shortcut])
	}
	if v, ok := sys.EntryVersion(); !ok || v != "1.0.0" {
		t.Fatalf("entry version = %q, %v", v, ok)
	}
	if err := Install(sys, l, strings.NewReader("app v2"), "v2.0.0", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, l.Executable); got != "app v2" {
		t.Fatalf("reinstalled app = %q", got)
	}
	if v, _ := sys.EntryVersion(); v != "2.0.0" {
		t.Fatalf("entry version after reinstall = %q", v)
	}
}

func TestInstallReportsRegistryFailure(t *testing.T) {
	t.Parallel()
	l := testLayout(t)
	boom := errors.New("access denied")
	err := Install(&fakeSystem{failEntry: boom}, l, strings.NewReader("app"), "v1.0.0", t.TempDir())
	if !errors.Is(err, boom) {
		t.Fatalf("Install = %v, want the registry failure", err)
	}
}

func TestRefresh(t *testing.T) {
	t.Parallel()
	l := testLayout(t)
	sys := &fakeSystem{}
	// Without an entry, a copy unpacked from the archive stays unregistered.
	if err := Refresh(sys, l, "v1.0.0"); err != nil || sys.hasEntry {
		t.Fatalf("Refresh without an entry = %v, entry %v", err, sys.hasEntry)
	}
	if err := Install(sys, l, strings.NewReader("app"), "v1.0.0", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if err := Refresh(sys, l, "v1.1.0"); err != nil {
		t.Fatal(err)
	}
	if v, _ := sys.EntryVersion(); v != "1.1.0" {
		t.Fatalf("refreshed version = %q", v)
	}
	// An older copy that starts late leaves the newer entry alone.
	if err := Refresh(sys, l, "v1.0.0"); err != nil {
		t.Fatal(err)
	}
	if v, _ := sys.EntryVersion(); v != "1.1.0" {
		t.Fatalf("an older copy rewrote the entry to %q", v)
	}
}

func TestRefreshLeavesTheEntryToAnInstallInProgress(t *testing.T) {
	t.Parallel()
	l := testLayout(t)
	sys := &fakeSystem{}
	if err := Install(sys, l, strings.NewReader("app"), "v1.0.0", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	// Setup or an update holds the lock while it replaces the app.
	lock, err := selfupdate.LockInstallation(l.Executable)
	if err != nil {
		t.Fatal(err)
	}
	refreshed := Refresh(sys, l, "v1.1.0")
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	if refreshed == nil {
		t.Fatal("Refresh wrote the entry while an install held the lock")
	}
	if v, _ := sys.EntryVersion(); v != "1.0.0" {
		t.Fatalf("entry = %q, want it left to the install", v)
	}
}

func TestUninstallRunningApp(t *testing.T) {
	t.Parallel()
	l := testLayout(t)
	sys := &fakeSystem{}
	if err := Install(sys, l, strings.NewReader("app"), "v1.0.0", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	sys.protocol = `"` + l.Executable + `" "%1"`
	for _, name := range []string{l.Executable + ".old", l.Executable + ".update.lock"} {
		if err := os.WriteFile(name, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(l.Dir, ".enbu-desktop.exe.update-123-stage"), 0o700); err != nil {
		t.Fatal(err)
	}
	temp := t.TempDir()
	if err := Uninstall(sys, l, l.Executable, temp); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(l.Dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("installation directory remains: %v", err)
	}
	if _, err := os.Stat(l.Shortcut); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("shortcut remains: %v", err)
	}
	if sys.hasEntry || !sys.deletedProt {
		t.Fatalf("entry %v, protocol deleted %v", sys.hasEntry, sys.deletedProt)
	}
	moved, err := filepath.Glob(filepath.Join(temp, ".enbu-uninstall-*", ExecutableName))
	if err != nil || len(moved) != 1 {
		t.Fatalf("the running app was not moved to the temporary directory: %v %v", moved, err)
	}
}

func TestUninstallKeepsForeignFilesAndHandler(t *testing.T) {
	t.Parallel()
	l := testLayout(t)
	sys := &fakeSystem{}
	if err := Install(sys, l, strings.NewReader("app"), "v1.0.0", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	other := `"C:\Downloads\enbu-desktop.exe" "%1"`
	sys.protocol = other
	notes := filepath.Join(l.Dir, "notes.txt")
	if err := os.WriteFile(notes, []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Run from elsewhere (the setup program), so nothing moves away.
	if err := Uninstall(sys, l, filepath.Join(t.TempDir(), "setup.exe"), t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, notes); got != "mine" {
		t.Fatalf("a foreign file changed: %q", got)
	}
	if _, err := os.Stat(l.Executable); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the app remains: %v", err)
	}
	if sys.protocol != other {
		t.Fatal("another copy's enbu:// handler was removed")
	}
}

func TestUninstallContinuesPastFailures(t *testing.T) {
	t.Parallel()
	l := testLayout(t)
	boom := errors.New("registry locked")
	sys := &fakeSystem{failDelete: boom}
	if err := Install(sys, l, strings.NewReader("app"), "v1.0.0", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	err := Uninstall(sys, l, "", t.TempDir())
	if !errors.Is(err, boom) {
		t.Fatalf("Uninstall = %v, want the registry failure", err)
	}
	if _, err := os.Stat(l.Executable); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the app remains after a registry failure: %v", err)
	}
}

func TestUninstallWithoutInstallation(t *testing.T) {
	t.Parallel()
	l := testLayout(t)
	if err := Uninstall(&fakeSystem{}, l, "", t.TempDir()); err != nil {
		t.Fatalf("Uninstall of nothing = %v", err)
	}
}

func TestInstallElsewhereRemovesTheOldCopy(t *testing.T) {
	t.Parallel()
	old := testLayout(t)
	sys := &fakeSystem{}
	if err := Install(sys, old, strings.NewReader("app v1"), "v1.0.0", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	moved := old.Moved(ChosenDir(t.TempDir()))
	if got := Registered(sys, moved); got != old {
		t.Fatalf("Registered = %+v, want the first installation %+v", got, old)
	}
	if err := Install(sys, moved, strings.NewReader("app v2"), "v2.0.0", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, moved.Executable); got != "app v2" {
		t.Fatalf("new copy = %q", got)
	}
	if _, err := os.Stat(old.Dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the old installation remains: %v", err)
	}
	if got := Registered(sys, old); got != moved {
		t.Fatalf("Registered = %+v, want %+v", got, moved)
	}
}

func TestInstallRemovesAppsEarlierUninstallsMovedAway(t *testing.T) {
	t.Parallel()
	temp := t.TempDir()
	left := filepath.Join(temp, ".enbu-uninstall-1", ExecutableName)
	other := filepath.Join(temp, "other", "keep.txt")
	for _, name := range []string{left, other} {
		if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := Install(&fakeSystem{}, testLayout(t), strings.NewReader("app"), "v1.0.0", temp); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Dir(left)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the moved-away app remains: %v", err)
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatalf("an unrelated temporary file went: %v", err)
	}
}

func TestUninstallKeepsTheEntryWhileTheAppStays(t *testing.T) {
	t.Parallel()
	l := testLayout(t)
	sys := &fakeSystem{}
	if err := Install(sys, l, strings.NewReader("app"), "v1.0.0", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	// A path Remove cannot delete stands in for a program Windows keeps.
	if err := os.Remove(l.Executable); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(l.Executable, "busy"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := Uninstall(sys, l, "", t.TempDir()); err == nil {
		t.Fatal("Uninstall succeeded with the app still in place")
	}
	if !sys.hasEntry {
		t.Fatal("the entry went, so Settings > Apps cannot retry")
	}
	if _, err := os.Stat(l.Shortcut); err != nil {
		t.Fatalf("the shortcut went before the app: %v", err)
	}
}

func TestUninstallKeepsTheEntryWhileLeftoversStay(t *testing.T) {
	t.Parallel()
	l := testLayout(t)
	sys := &fakeSystem{}
	if err := Install(sys, l, strings.NewReader("app"), "v1.0.0", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	// An update backup Remove cannot delete, while the app itself goes.
	if err := os.MkdirAll(filepath.Join(l.Executable+".old", "busy"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := Uninstall(sys, l, "", t.TempDir()); err == nil {
		t.Fatal("Uninstall succeeded with files left behind")
	}
	if !sys.hasEntry {
		t.Fatal("the entry went, so Settings > Apps cannot retry")
	}
}

func TestFailedUninstallOfTheRunningAppPutsItBack(t *testing.T) {
	t.Parallel()
	l := testLayout(t)
	sys := &fakeSystem{}
	if err := Install(sys, l, strings.NewReader("app"), "v1.0.0", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(l.Executable+".old", "busy"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := Uninstall(sys, l, l.Executable, t.TempDir()); err == nil {
		t.Fatal("Uninstall succeeded with files left behind")
	}
	// The entry's uninstall command must still find the app to retry.
	if got := readFile(t, l.Executable); got != "app" || !sys.hasEntry {
		t.Fatalf("app = %q, entry %v; want both kept for a retry", got, sys.hasEntry)
	}
}

func TestRemoveMovedAwayIgnoresLinks(t *testing.T) {
	t.Parallel()
	temp, elsewhere := t.TempDir(), t.TempDir()
	victim := filepath.Join(elsewhere, ExecutableName)
	if err := os.WriteFile(victim, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, filepath.Join(temp, ".enbu-uninstall-planted")); err != nil {
		t.Skip("symbolic links unavailable:", err)
	}
	removeMovedAway(temp)
	if _, err := os.Stat(victim); err != nil {
		t.Fatalf("the delete followed a link: %v", err)
	}
}

func TestMoveBackKeepsANewerApp(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	moved, target := filepath.Join(dir, "moved.exe"), filepath.Join(dir, ExecutableName)
	for name, body := range map[string]string{moved: "old", target: "new"} {
		if err := os.WriteFile(name, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := moveBack(moved, target); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, target); got != "new" {
		t.Fatalf("app = %q, want the reinstalled copy kept", got)
	}
}

func TestInstallIntoTheSameDirectoryByAnotherPathKeepsTheApp(t *testing.T) {
	t.Parallel()
	l := testLayout(t)
	sys := &fakeSystem{}
	if err := Install(sys, l, strings.NewReader("app v1"), "v1.0.0", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	// A link stands in for a junction to the installed directory.
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(l.Dir, link); err != nil {
		t.Skip("symbolic links unavailable:", err)
	}
	again := l.Moved(link)
	if err := Install(sys, again, strings.NewReader("app v2"), "v2.0.0", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, l.Executable); got != "app v2" {
		t.Fatalf("installed app = %q, want the new copy", got)
	}
}

func TestRemoveMovedAwayKeepsFilesItDidNotMove(t *testing.T) {
	t.Parallel()
	temp := t.TempDir()
	dir := filepath.Join(temp, ".enbu-uninstall-someone-else")
	keep := filepath.Join(dir, "keep.txt")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{keep, filepath.Join(dir, ExecutableName)} {
		if err := os.WriteFile(name, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	removeMovedAway(temp)
	if _, err := os.Stat(keep); err != nil {
		t.Fatalf("a file moveAway did not write went: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, ExecutableName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the moved-away app remains: %v", err)
	}
}

func TestUninstallKeepsDirectoriesSelfupdateDidNotStage(t *testing.T) {
	t.Parallel()
	l := testLayout(t)
	sys := &fakeSystem{}
	if err := Install(sys, l, strings.NewReader("app"), "v1.0.0", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	kept := filepath.Join(l.Dir, ".enbu-desktop.exe.update-backup-stage")
	staged := filepath.Join(l.Dir, ".enbu-desktop.exe.update-42-stage")
	for _, dir := range []string{kept, staged} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := Uninstall(sys, l, "", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(kept); err != nil {
		t.Fatalf("a directory enbu did not write went: %v", err)
	}
	if _, err := os.Stat(staged); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("abandoned staging remains: %v", err)
	}
}

func TestMoveAwayFallsBackToTheNextDirectory(t *testing.T) {
	t.Parallel()
	self := filepath.Join(t.TempDir(), ExecutableName)
	if err := os.WriteFile(self, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	beside := t.TempDir()
	to, err := moveAway(self, filepath.Join(t.TempDir(), "missing"), beside)
	if err != nil {
		t.Fatal(err)
	}
	moved, err := filepath.Glob(filepath.Join(beside, movedAwayPattern, ExecutableName))
	if err != nil || len(moved) != 1 || moved[0] != to {
		t.Fatalf("moved = %v (reported %q), %v", moved, to, err)
	}
}

func TestParent(t *testing.T) {
	t.Parallel()
	for dir, want := range map[string]string{`C:\L\enbu`: `C:\L`, `D:\enbu`: `D:\`, "/tmp/a/enbu": "/tmp/a"} {
		if got := parent(dir); got != want {
			t.Errorf("parent(%q) = %q, want %q", dir, got, want)
		}
	}
}

func TestRenameNoReplaceMovesOnlyOntoNothing(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	from, to := filepath.Join(dir, "from"), filepath.Join(dir, "to")
	if err := os.WriteFile(from, []byte("app"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := renameNoReplace(from, to); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, to); got != "app" {
		t.Fatalf("moved file = %q, want app", got)
	}
	if _, err := os.Lstat(from); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("old name still there: %v", err)
	}
	if err := os.WriteFile(from, []byte("other"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := renameNoReplace(from, to); err == nil {
		t.Fatal("rename replaced an existing file")
	}
	if got := readFile(t, to); got != "app" {
		t.Fatalf("target = %q, want it untouched", got)
	}
}
