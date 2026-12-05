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
	target := t.TempDir()
	if err := os.MkdirAll(filepath.Join(target, "certs"), 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "linked")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symbolic links unavailable: %v", err)
	}
	a := &app.App{DataDir: t.TempDir(), RepositoryDir: target}
	got, err := folderPaths(a, "", []string{filepath.Join(link, "certs", "a.pem"), filepath.Join(link, ".env")})
	if err != nil || !slices.Equal(got, []string{"certs/a.pem", ".env"}) {
		t.Fatalf("folderPaths = %v, %v", got, err)
	}
	if _, err := folderPaths(a, "", []string{filepath.Join(t.TempDir(), "x")}); err == nil {
		t.Fatal("a path outside the folder was accepted")
	}
}

// Relative paths are relative to the working folder the CLI was given, here
// a subfolder of the workspace.
func TestFolderPathsAreRelativeToTheWorkingFolder(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	a := &app.App{DataDir: t.TempDir(), RepositoryDir: root}
	got, err := folderPaths(a, filepath.Join(root, "config"), []string{"app.env", filepath.Join("..", ".env")})
	if err != nil || !slices.Equal(got, []string{"config/app.env", ".env"}) {
		t.Fatalf("folderPaths = %v, %v", got, err)
	}
	if _, err := folderPaths(a, root, []string{filepath.Join("..", "x")}); err == nil {
		t.Fatal("a path above the folder was accepted")
	}
}
