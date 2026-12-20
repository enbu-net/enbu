package wininstall

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/enbu-net/enbu/pkg/selfupdate"
)

// System is the part of Windows an installation touches besides its files:
// the user's registry and the Start menu. Tests stand in for it.
type System interface {
	// EntryVersion is the DisplayVersion of the uninstall entry; ok is false
	// without an entry.
	EntryVersion() (version string, ok bool)
	// InstallLocation is the InstallLocation of the uninstall entry; ok is
	// false without one.
	InstallLocation() (dir string, ok bool)
	WriteEntry(values []Value) error
	// DeleteEntry removes the uninstall entry; a missing one is no error.
	DeleteEntry() error
	CreateShortcut(shortcut, target, dir string) error
	// ProtocolCommand is the command of the enbu:// handler; ok is false
	// without one.
	ProtocolCommand() (command string, ok bool)
	// DeleteProtocol removes the enbu:// handler; a missing one is no error.
	DeleteProtocol() error
}

// Install places the executable read from src at l.Executable (replacing an
// installed copy the way an update does), and creates the Start menu
// shortcut and the uninstall entry. It is safe to run again: a second run
// repairs an installation or changes its version. An installation in
// another directory is removed once the new one is in place.
func Install(sys System, l Layout, src io.Reader, version, tempDir string) error {
	removeMovedAway(tempDir)
	removeMovedAway(parent(l.Dir))
	previous, moved := sys.InstallLocation()
	moved = moved && previous != "" && !strings.EqualFold(clean(previous), clean(l.Dir))
	if err := os.MkdirAll(l.Dir, 0o755); err != nil { //nolint:gosec // the app directory is the user's own and must be listable.
		return fmt.Errorf("creating the installation directory: %w", err)
	}
	if err := selfupdate.InstallExecutable(l.Executable, src); err != nil {
		return fmt.Errorf("copying the app: %w", err)
	}
	info, err := os.Stat(l.Executable)
	if err != nil {
		return err
	}
	// The entry first: it records the copy now in place, and uninstalls it
	// even if the shortcut fails.
	if err := sys.WriteEntry(Entry(l, version, info.Size())); err != nil {
		return fmt.Errorf("registering the app with Windows: %w", err)
	}
	if err := sys.CreateShortcut(l.Shortcut, l.Executable, l.Dir); err != nil {
		return fmt.Errorf("creating the Start menu shortcut: %w", err)
	}
	if moved && !sameDir(previous, l.Dir) {
		// The old copy may still run; what cannot go now stays.
		_ = removeFiles(l.Moved(previous))
	}
	return nil
}

// Refresh updates the uninstall entry after the app updated itself, so
// Settings > Apps shows the version that runs. Without an entry the app was
// not installed by the installer, and nothing changes. Updates only move
// forward, so an entry at this version or a newer one stays: an older copy
// still starting while setup installs a newer one cannot take it back. The
// check and the write happen under the installation lock, so no install or
// update replaces the app in between; while one holds it, Refresh fails and
// leaves the entry to that install.
func Refresh(sys System, l Layout, version string) error {
	if _, ok := sys.EntryVersion(); !ok {
		return nil
	}
	lock, err := selfupdate.LockInstallation(l.Executable)
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()
	current, ok := sys.EntryVersion()
	if !ok {
		return nil
	}
	if recorded := "v" + current; selfupdate.IsRelease(recorded) && !selfupdate.Newer(recorded, version) {
		return nil
	}
	info, err := os.Stat(l.Executable)
	if err != nil {
		return err
	}
	return sys.WriteEntry(Entry(l, version, info.Size()))
}

// Uninstall removes what Install created and the enbu:// handler the
// installed app registered. self is the running executable: when it is the
// installed app, it first moves into a new directory under tempDir (or,
// when tempDir is on another volume, beside the installation directory),
// since Windows cannot delete a running program but can move it. The
// uninstall entry, shortcut and handler go only once the app is gone, so a
// failed uninstall can be retried from Settings > Apps. The user's data
// (identities, workspaces, settings) lives elsewhere and stays, and so does
// any file in the installation directory that enbu did not write.
func Uninstall(sys System, l Layout, self, tempDir string) error {
	// An earlier uninstall's moved app has stopped running by now.
	removeMovedAway(tempDir)
	removeMovedAway(parent(l.Dir))
	moved := ""
	if l.Holds(self) {
		var err error
		if moved, err = moveAway(self, tempDir, parent(l.Dir)); err != nil {
			return fmt.Errorf("moving the running app away: %w", err)
		}
	}
	// Anything left behind keeps the entry, and the app goes back where the
	// entry points, so Settings > Apps can retry.
	if errs := removeFiles(l); len(errs) > 0 {
		if moved != "" {
			errs = append(errs, moveBack(moved, l.Executable))
		}
		return errors.Join(errs...)
	}
	if _, err := os.Lstat(l.Executable); err == nil {
		return errors.New("the app is still in place")
	}
	var errs []error
	if err := sys.DeleteEntry(); err != nil {
		errs = append(errs, fmt.Errorf("removing the uninstall entry: %w", err))
	}
	if err := removeIfExists(l.Shortcut); err != nil {
		errs = append(errs, fmt.Errorf("removing the Start menu shortcut: %w", err))
	}
	if command, ok := sys.ProtocolCommand(); ok && l.ClaimsProtocol(command) {
		if err := sys.DeleteProtocol(); err != nil {
			errs = append(errs, fmt.Errorf("removing the enbu:// handler: %w", err))
		}
	}
	return errors.Join(errs...)
}

// moveBack returns the moved app to target unless an install put a new app
// there meanwhile, which wins.
func moveBack(moved, target string) error {
	// A hard link, unlike a rename, never replaces what is at target. The
	// moved name stays until removeMovedAway, since the app still runs.
	if err := os.Link(moved, target); err != nil {
		if _, statErr := os.Lstat(target); statErr == nil {
			return nil
		}
		return fmt.Errorf("moving the app back: %w", err)
	}
	return nil
}

// movedAwayPattern matches the directories moveAway creates.
const movedAwayPattern = ".enbu-uninstall-*"

// moveAway moves the running executable into a new directory under the
// first of dirs it can, and returns its new path: a rename cannot cross
// volumes. Windows cleans the temporary folder only when Storage Sense or
// Disk Cleanup runs, so the next install or uninstall removes it (see
// removeMovedAway); it cannot be deleted while it runs, and scheduling the
// delete for the next restart needs an administrator.
func moveAway(self string, dirs ...string) (string, error) {
	var errs []error
	for _, parent := range dirs {
		dir, err := os.MkdirTemp(parent, strings.TrimSuffix(movedAwayPattern, "*"))
		if err != nil {
			errs = append(errs, err)
			continue
		}
		moved := filepath.Join(dir, ExecutableName)
		if err := os.Rename(self, moved); err != nil {
			_ = os.Remove(dir)
			errs = append(errs, err)
			continue
		}
		return moved, nil
	}
	return "", errors.Join(errs...)
}

// removeMovedAway deletes the apps earlier uninstalls moved under dir. One
// still running stays until a later run. Only the app moveAway put there
// goes, and its directory only once empty, so a matching directory someone
// else made keeps its files.
func removeMovedAway(dir string) {
	dirs, err := filepath.Glob(filepath.Join(dir, movedAwayPattern))
	if err != nil {
		return
	}
	for _, moved := range dirs {
		// moveAway made a plain directory; a link or junction someone else
		// planted there would lead the delete elsewhere.
		if info, err := os.Lstat(moved); err != nil || !info.IsDir() {
			continue
		}
		if removeIfExists(filepath.Join(moved, ExecutableName)) == nil {
			_ = os.Remove(moved)
		}
	}
}

// sameDir reports whether two paths name one directory, also through a
// junction or a different spelling.
func sameDir(a, b string) bool {
	ai, err := os.Stat(a)
	if err != nil {
		return false
	}
	bi, err := os.Stat(b)
	return err == nil && os.SameFile(ai, bi)
}

// parent is the directory holding dir; a drive's root keeps its backslash.
func parent(dir string) string {
	up := dir[:max(strings.LastIndexAny(dir, `\/`), 0)]
	if strings.HasSuffix(up, ":") {
		up += `\`
	}
	return up
}

// removeFiles deletes what enbu writes into the installation directory: the
// app, the backup and lock an update leaves, and abandoned update staging.
// The directory goes only once it is empty.
func removeFiles(l Layout) []error {
	var errs []error
	for _, name := range []string{l.Executable, l.Executable + ".old", l.Executable + ".update.lock"} {
		if err := removeIfExists(name); err != nil {
			errs = append(errs, err)
		}
	}
	staged, err := selfupdate.StagingPaths(l.Executable)
	if err != nil {
		errs = append(errs, err)
	}
	for _, staging := range staged {
		if err := os.RemoveAll(staging); err != nil {
			errs = append(errs, err)
		}
	}
	if len(errs) == 0 {
		// Files enbu did not write keep the directory.
		_ = os.Remove(l.Dir)
	}
	return errs
}

func removeIfExists(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
