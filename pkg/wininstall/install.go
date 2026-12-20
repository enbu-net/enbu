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
	if err := sys.CreateShortcut(l.Shortcut, l.Executable, l.Dir); err != nil {
		return fmt.Errorf("creating the Start menu shortcut: %w", err)
	}
	if err := sys.WriteEntry(Entry(l, version, info.Size())); err != nil {
		return fmt.Errorf("registering the app with Windows: %w", err)
	}
	if moved {
		// The old copy may still run; what cannot go now stays.
		_ = removeFiles(l.Moved(previous))
	}
	return nil
}

// Refresh updates the uninstall entry after the app updated itself, so
// Settings > Apps shows the version that runs. Without an entry the app was
// not installed by the installer, and nothing changes.
func Refresh(sys System, l Layout, version string) error {
	if _, ok := sys.EntryVersion(); !ok {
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
// installed app, it first moves into a new directory under tempDir, since
// Windows cannot delete a running program but can move it. The user's data
// (identities, workspaces, settings) lives elsewhere and stays, and so does
// any file in the installation directory that enbu did not write.
func Uninstall(sys System, l Layout, self, tempDir string) error {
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
	// An earlier uninstall's moved app has stopped running by now.
	removeMovedAway(tempDir)
	if l.Holds(self) {
		if err := moveAway(self, tempDir); err != nil {
			errs = append(errs, fmt.Errorf("moving the running app away: %w", err))
		}
	}
	errs = append(errs, removeFiles(l)...)
	return errors.Join(errs...)
}

// movedAwayPattern matches the directories moveAway creates.
const movedAwayPattern = "enbu-uninstall-*"

// moveAway moves the running executable into a new directory under tempDir.
// Windows cleans the temporary folder only when Storage Sense or Disk
// Cleanup runs, so the next install or uninstall removes it (see
// removeMovedAway); it cannot be deleted while it runs, and scheduling the
// delete for the next restart needs an administrator.
func moveAway(self, tempDir string) error {
	dir, err := os.MkdirTemp(tempDir, strings.TrimSuffix(movedAwayPattern, "*"))
	if err != nil {
		return err
	}
	if err := os.Rename(self, filepath.Join(dir, ExecutableName)); err != nil {
		_ = os.Remove(dir)
		return err
	}
	return nil
}

// removeMovedAway deletes the apps earlier uninstalls moved under tempDir.
// One still running stays until a later run.
func removeMovedAway(tempDir string) {
	dirs, err := filepath.Glob(filepath.Join(tempDir, movedAwayPattern))
	if err != nil {
		return
	}
	for _, dir := range dirs {
		_ = os.RemoveAll(dir)
	}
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
	entries, err := os.ReadDir(l.Dir)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
		return errs
	}
	for _, entry := range entries {
		if entry.IsDir() && isStaging(entry.Name()) {
			if err := os.RemoveAll(filepath.Join(l.Dir, entry.Name())); err != nil {
				errs = append(errs, err)
			}
		}
	}
	if len(errs) == 0 {
		// Files enbu did not write keep the directory.
		_ = os.Remove(l.Dir)
	}
	return errs
}

// isStaging matches the directories selfupdate stages an update in.
func isStaging(name string) bool {
	return strings.HasPrefix(name, "."+ExecutableName+".update-") && strings.HasSuffix(name, "-stage")
}

func removeIfExists(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
