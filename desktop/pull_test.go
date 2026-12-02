package desktop

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/app"
)

// A .env enbu did not write is left alone and reported, and replace
// overwrites it, as the CLI does with --replace.
func TestDesktopPullReportsAndCanReplace(t *testing.T) {
	t.Parallel()
	f := newMembersFixture(t)
	if err := addShown(t, f.alice, "", "KEY", "v1"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(f.alice.repoPath, ".env")
	if err := os.WriteFile(path, []byte("LOCAL_ONLY=\"1\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	result, err := f.alice.PullSecrets("", false, []string{".env"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.Output != ".env" || result.Count != 1 || len(result.Files.Blocked) != 1 || result.Files.Blocked[0] != ".env" {
		t.Fatalf("result = %+v", result)
	}
	if got, _ := os.ReadFile(path); string(got) != "LOCAL_ONLY=\"1\"\n" {
		t.Fatalf("the file was overwritten without replace:\n%s", got)
	}
	result, err = f.alice.PullSecrets("", true, []string{".env"}, nil)
	if err != nil || len(result.Files.Blocked) != 0 {
		t.Fatalf("replace: %+v %v", result, err)
	}
	if got, _ := os.ReadFile(path); !strings.Contains(string(got), "KEY=\"v1\"") || strings.Contains(string(got), "LOCAL_ONLY") {
		t.Fatalf("file after replace:\n%s", got)
	}
}

// A file at a new path is saved only once the person agrees to it.
func TestDesktopPullSavesNewFilesOnlyWhenConfirmed(t *testing.T) {
	t.Parallel()
	f := newMembersFixture(t)
	if err := addShown(t, f.alice, "", "KEY", "v1"); err != nil {
		t.Fatal(err)
	}
	if err := f.alice.app.AddFile(f.alice.context(), app.Env(""), "certs/a.pem", []byte("cert")); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(f.alice.repoPath, "certs", "a.pem")
	result, err := f.alice.PullSecrets("", false, nil, nil)
	if err != nil || len(result.Files.Pending) != 2 || result.Files.Pending[1] != "certs/a.pem" {
		t.Fatalf("pull = %+v, %v", result, err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("saved without confirmation: %v", err)
	}
	result, err = f.alice.PullSecrets("", false, result.Files.Pending, nil)
	if err != nil || len(result.Files.Written) != 2 {
		t.Fatalf("confirmed pull = %+v, %v", result, err)
	}
	if got, _ := os.ReadFile(path); string(got) != "cert" {
		t.Fatalf("saved = %q", got)
	}
}
