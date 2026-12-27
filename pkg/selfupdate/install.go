package selfupdate

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/enbu-net/enbu/pkg/fsutil"
)

// maxBinarySize bounds what an archive may unpack, so a broken or hostile
// archive cannot fill the disk. The desktop binary is about 60 MB.
const maxBinarySize = 512 << 20

// linuxBinaryName is the desktop binary inside the Linux archive.
const linuxBinaryName = "enbu-desktop"

// Install replaces target (see Target) with the app in a verified release
// asset: the archive on Linux and macOS, the executable itself on Windows. It reads the archive through the handle that was verified, not by
// its name, so the file cannot be swapped in between (the disk image, which
// hdiutil opens by name, lives in the user's private cache directory). The
// new copy is written beside target first and then renamed into place, so a
// failure leaves the running app as it was.
func Install(ctx context.Context, goos string, archive *os.File, target string) error {
	if _, err := archive.Seek(0, io.SeekStart); err != nil {
		return err
	}
	switch goos {
	case goosLinux:
		return installBinary(target, func(w io.Writer) error { return extractTarGz(archive, linuxBinaryName, w) }, false)
	case goosWindows:
		return installBinary(target, func(w io.Writer) error { return copyLimited(w, archive) }, true)
	case goosDarwin:
		return installApp(ctx, archive.Name(), target)
	default:
		return fmt.Errorf("self-update is not supported on %s", goos)
	}
}

// ErrInUse reports that another enbu holds this installation: it is
// installing or updating it, or still runs the copy an update moved aside.
var ErrInUse = errors.New("another enbu is installing, updating or running this installation")

// ErrNotWritable reports that the folder of the installation cannot be
// written: its lock or the staging copy beside it could not be created.
var ErrNotWritable = errors.New("the installation folder cannot be written")

// notWritable marks a permission error creating files in the installation
// folder.
func notWritable(err error) error {
	if errors.Is(err, fs.ErrPermission) {
		return fmt.Errorf("%w: %w", ErrNotWritable, err)
	}
	return err
}

// InstallExecutable writes the executable read from src to target the way an
// update replaces the app: staged beside target, then renamed into place, with
// a running Windows binary moved to target.old first (see CleanUp). The
// Windows installer uses it to place the app.
func InstallExecutable(target string, src io.Reader) error {
	_, err := os.Lstat(target)
	moveAside := err == nil && runtime.GOOS == goosWindows
	return installBinary(target, func(w io.Writer) error { return copyLimited(w, src) }, moveAside)
}

// removeOld deletes the copy an earlier update moved aside, and renameAside
// moves the current copy to its place. Tests replace them to stand in for
// Windows, which refuses to delete or replace a running program.
var (
	removeOld   = os.Remove
	renameAside = os.Rename
)

func regularFile(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular()
}

// installBinary stages a new binary beside target and renames it over
// target. Windows cannot replace a running executable, but it can rename
// one, so there the old binary moves to target.old first (see CleanUp).
func installBinary(target string, extract func(io.Writer) error, moveAside bool) error {
	target, lock, err := lockTarget(target)
	if err != nil {
		return notWritable(err)
	}
	defer func() { _ = lock.Close() }()
	staging, err := prepareStaging(target)
	if err != nil {
		return notWritable(err)
	}
	defer func() { _ = os.RemoveAll(staging) }()
	next := filepath.Join(staging, filepath.Base(target))
	f, err := os.OpenFile(next, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o755) //nolint:gosec // the new executable must be runnable.
	if err != nil {
		return notWritable(err)
	}
	if err := f.Chmod(0o755); err != nil {
		_ = f.Close()
		return err
	}
	if err := extract(f); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if moveAside {
		old := target + ".old"
		removed := removeOld(old)
		if err := renameAside(target, old); err != nil {
			if removed != nil && !errors.Is(removed, fs.ErrNotExist) && regularFile(old) {
				// target.old stays and blocks the move. The folder is
				// writable (the staging copy beside it was just made), so
				// on Windows this means the copy an update moved there is
				// still running: it has not restarted yet. Deleting a
				// running program fails with access denied, the same error
				// a permission problem gives, so the error kind cannot
				// tell the two apart; the writable folder does. Anything
				// other than a file there is no program, so it stays an
				// ordinary error.
				return fmt.Errorf("%w: %w", ErrInUse, err)
			}
			return err
		}
		if err := os.Rename(next, target); err != nil {
			_ = os.Rename(old, target)
			return err
		}
		return nil
	}
	return os.Rename(next, target)
}

// LockInstallation takes, without waiting, the lock that installing or
// updating the executable at target holds, so a caller can change what
// records the installation without an update or install in between.
func LockInstallation(target string) (io.Closer, error) {
	_, lock, err := lockTarget(target)
	if err != nil {
		return nil, err
	}
	return lock, nil
}

func lockTarget(target string) (string, *fsutil.Lock, error) {
	// Resolve the parent so an alias to the install directory uses the same
	// lock. The target itself can be absent halfway through a Windows update.
	dir, err := filepath.EvalSymlinks(filepath.Dir(target))
	if err != nil {
		return "", nil, err
	}
	target = filepath.Join(dir, filepath.Base(target))
	var lock *fsutil.Lock
	if runtime.GOOS == goosWindows {
		lock, err = fsutil.LockFile(target+".update.lock", false)
	} else {
		// Lock the directory inode so shared Unix installs need no private
		// marker file, and replacing the target keeps the lock in force.
		lock, err = fsutil.LockExisting(dir, false)
	}
	if fsutil.LockBusy(err) {
		return "", nil, fmt.Errorf("locking the installation: %w: %w", ErrInUse, err)
	}
	if err != nil {
		return "", nil, fmt.Errorf("locking the installation: %w", err)
	}
	return target, lock, nil
}

func stagingPrefix(target string) string { return "." + filepath.Base(target) + ".update-" }

// prepareStaging must run under the installation lock. Cleanup is best effort:
// a shared Unix install may hold private staging owned by another user.
func prepareStaging(target string) (string, error) {
	cleanStaging(target)
	return os.MkdirTemp(filepath.Dir(target), stagingPrefix(target)+"*-stage")
}

// StagingPaths lists the directories beside target where updates were
// staged and abandoned.
func StagingPaths(target string) ([]string, error) {
	dir := filepath.Dir(target)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, entry := range entries {
		id, ok := strings.CutPrefix(entry.Name(), stagingPrefix(target))
		id, stage := strings.CutSuffix(id, "-stage")
		if !entry.IsDir() || !ok || !stage || id == "" {
			continue
		}
		if strings.Trim(id, "0123456789") == "" {
			paths = append(paths, filepath.Join(dir, entry.Name()))
		}
	}
	return paths, nil
}

func cleanStaging(target string) {
	paths, _ := StagingPaths(target)
	for _, staging := range paths {
		_ = os.RemoveAll(staging)
	}
}

// CleanUp removes abandoned staging and a Windows backup once it has stopped
// running. The installation lock also protects an update currently staging.
func CleanUp(target string) {
	_, oldErr := os.Lstat(target + ".old")
	if staged, err := StagingPaths(target); os.IsNotExist(oldErr) && err == nil && len(staged) == 0 {
		return
	}
	target, lock, err := lockTarget(target)
	if err != nil {
		return
	}
	defer func() { _ = lock.Close() }()
	cleanStaging(target)
	if info, err := os.Lstat(target + ".old"); err != nil || !info.Mode().IsRegular() {
		return
	}
	if _, err := os.Stat(target); err == nil {
		_ = os.Remove(target + ".old")
	}
}

func copyLimited(w io.Writer, r io.Reader) error {
	n, err := io.Copy(w, io.LimitReader(r, maxBinarySize+1))
	if err != nil {
		return err
	}
	if n > maxBinarySize {
		return errors.New("archive entry is too large")
	}
	return nil
}

func extractTarGz(archive io.Reader, name string, w io.Writer) error {
	gz, err := gzip.NewReader(archive)
	if err != nil {
		return err
	}
	defer func() { _ = gz.Close() }()
	tr := tar.NewReader(gz)
	for {
		header, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return fmt.Errorf("%s is not in the archive", name)
		}
		if err != nil {
			return err
		}
		if header.Typeflag == tar.TypeReg && path.Clean(header.Name) == name {
			return copyLimited(w, tr)
		}
	}
}

// installApp mounts the disk image, copies the app bundle in it beside
// target with ditto (which keeps the bundle's signature and attributes), and
// swaps the two bundles by renaming.
func installApp(ctx context.Context, dmg, target string) error {
	target, lock, err := lockTarget(target)
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()
	mount, err := os.MkdirTemp("", "enbu-update-")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(mount) }()
	attach := exec.CommandContext(ctx, "hdiutil", "attach", "-nobrowse", "-readonly", "-noautoopen", "-mountpoint", mount, dmg)
	if out, err := attach.CombinedOutput(); err != nil {
		return fmt.Errorf("mount the update: %w: %s", err, strings.TrimSpace(string(out)))
	}
	defer func() { _ = exec.Command("hdiutil", "detach", mount, "-force").Run() }()

	apps, err := filepath.Glob(filepath.Join(mount, "*.app"))
	if err != nil || len(apps) != 1 {
		return fmt.Errorf("the update holds %d app bundles, want 1", len(apps))
	}
	staging, err := prepareStaging(target)
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(staging) }()
	next := filepath.Join(staging, filepath.Base(target))
	if out, err := exec.CommandContext(ctx, "ditto", apps[0], next).CombinedOutput(); err != nil {
		_ = os.RemoveAll(next)
		return fmt.Errorf("copy the update: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return swapDirs(target, next)
}

// swapDirs puts next in target's place and removes the old target.
func swapDirs(target, next string) error {
	old := target + ".old"
	_ = os.RemoveAll(old)
	if err := os.Rename(target, old); err != nil {
		_ = os.RemoveAll(next)
		return err
	}
	if err := os.Rename(next, target); err != nil {
		_ = os.Rename(old, target)
		_ = os.RemoveAll(next)
		return err
	}
	_ = os.RemoveAll(old)
	return nil
}
