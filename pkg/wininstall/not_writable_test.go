package wininstall

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/selfupdate"
)

// Only a folder that cannot be written asks for another folder.
func TestInstallReportsAnUnwritableFolder(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("directory modes do not stop this user from writing")
	}
	l := testLayout(t)
	locked := t.TempDir()
	l.Dir = filepath.Join(locked, "enbu")
	l.Executable = filepath.Join(l.Dir, filepath.Base(l.Executable))
	if err := os.Chmod(locked, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })
	sys := &fakeSystem{}
	err := Install(sys, l, strings.NewReader("app"), "1.0.0", t.TempDir())
	if !errors.Is(err, selfupdate.ErrNotWritable) || !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("Install() = %v, want ErrNotWritable and its cause", err)
	}
	if sys.hasEntry {
		t.Error("a failed install left an uninstall entry")
	}
}

func TestInstallKeepsARefusedRegistryEntryApart(t *testing.T) {
	t.Parallel()
	sys := &fakeSystem{failEntry: fs.ErrPermission}
	err := Install(sys, testLayout(t), strings.NewReader("app"), "1.0.0", t.TempDir())
	if !errors.Is(err, fs.ErrPermission) || errors.Is(err, selfupdate.ErrNotWritable) {
		t.Fatalf("Install() = %v, want the registry's own error", err)
	}
}
