package cli

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/app"
)

// A workspace reached through a symbolic link, as macOS reaches /var through
// /private/var, still holds the files named through the link.
func TestFolderPathsThroughALinkedFolder(t *testing.T) {
	t.Parallel()
	real := t.TempDir()
	if err := os.MkdirAll(filepath.Join(real, "certs"), 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "linked")
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("symbolic links unavailable: %v", err)
	}
	a := &app.App{DataDir: t.TempDir(), RepositoryDir: real}
	got, err := folderPaths(a, []string{filepath.Join(link, "certs", "a.pem"), filepath.Join(link, ".env")})
	if err != nil || !slices.Equal(got, []string{"certs/a.pem", ".env"}) {
		t.Fatalf("folderPaths = %v, %v", got, err)
	}
	if _, err := folderPaths(a, []string{filepath.Join(t.TempDir(), "x")}); err == nil {
		t.Fatal("a path outside the folder was accepted")
	}
}
