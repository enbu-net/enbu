package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/apperr"
)

// pushPair is two members, each with a folder and local state of their own,
// who both pulled the default environment.
func pushPair(t *testing.T) (alice, bob *App) {
	t.Helper()
	alice, bob = sharedWorkspace(t)
	for _, a := range []*App{alice, bob} {
		a.DataDir = t.TempDir()
		if _, err := a.PullToFolder(bg, "default", PullOptions{ConfirmAll: true}); err != nil {
			t.Fatal(err)
		}
	}
	return alice, bob
}

func writeHere(t *testing.T, a *App, path, content string) {
	t.Helper()
	full := filepath.Join(a.RepositoryDir, filepath.FromSlash(path))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readHere(t *testing.T, a *App, path string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(a.RepositoryDir, filepath.FromSlash(path)))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func statusOf(t *testing.T, a *App) map[string]FileCondition {
	t.Helper()
	st, err := a.FileStatus(bg, "default")
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]FileCondition{}
	for _, f := range st.Files {
		out[f.Path] = f.State
	}
	return out
}

// Two people editing different lines of one .env each push, and both changes
// are kept: the second push merges, and updates its own copy.
func TestPushMergesChangesToDifferentLines(t *testing.T) {
	t.Parallel()
	alice, bob := pushPair(t)
	writeHere(t, alice, ".env", "# shared settings\nKEY=v1\nA=1\n")
	if _, err := alice.PushFiles(bg, Env("default"), PushOptions{}); err != nil {
		t.Fatal(err)
	}
	writeHere(t, bob, ".env", "KEY=v2\n")
	if got := statusOf(t, bob)[".env"]; got != FileDiverged {
		t.Fatalf("bob's status = %s", got)
	}
	result, err := bob.PushFiles(bg, Env("default"), PushOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(result.Pushed, []string{".env"}) || !slices.Equal(result.Merged, []string{".env"}) {
		t.Fatalf("push = %+v", result)
	}
	want := map[string]string{"KEY": "v2", "A": "1"}
	if got := listOK(t, alice); len(got) != 2 || got["KEY"] != want["KEY"] || got["A"] != want["A"] {
		t.Fatalf("variables = %v", got)
	}
	if here := readHere(t, bob, ".env"); !strings.Contains(here, "# shared settings") || !strings.Contains(here, "A=1") || !strings.Contains(here, "KEY=v2") {
		t.Fatalf("bob's copy was not updated to the merge:\n%s", here)
	}
	if got := statusOf(t, bob)[".env"]; got != FileSynced {
		t.Fatalf("bob after push = %s", got)
	}
	if got := statusOf(t, alice)[".env"]; got != FileOutdated {
		t.Fatalf("alice after bob's push = %s", got)
	}
	if _, err := alice.PullToFolder(bg, "default", PullOptions{}); err != nil {
		t.Fatal(err)
	}
	if got := statusOf(t, alice)[".env"]; got != FileSynced {
		t.Fatalf("alice after pull = %s", got)
	}
}

// A change that does not merge sends nothing until the person picks a side.
func TestPushRefusesAConflictUntilForced(t *testing.T) {
	t.Parallel()
	alice, bob := pushPair(t)
	writeHere(t, alice, ".env", "KEY=alice\n")
	if _, err := alice.PushFiles(bg, Env("default"), PushOptions{}); err != nil {
		t.Fatal(err)
	}
	writeHere(t, bob, ".env", "KEY=bob\n")
	if _, err := bob.PushFiles(bg, Env("default"), PushOptions{}); !apperr.Is(err, apperr.CodeFileConflict) {
		t.Fatalf("conflicting push = %v", err)
	}
	if got := listOK(t, alice)["KEY"]; got != "alice" {
		t.Fatalf("a refused push changed the environment: %q", got)
	}
	if readHere(t, bob, ".env") != "KEY=bob\n" {
		t.Fatal("a refused push changed the copy here")
	}
	if _, err := bob.PushFiles(bg, Env("default"), PushOptions{Force: true}); err != nil {
		t.Fatal(err)
	}
	if got := listOK(t, alice)["KEY"]; got != "bob" {
		t.Fatalf("forced push = %q", got)
	}
}

// A push sends only files the environment holds unless a path is named, and
// a named path is added; removing a file keeps the copy here and removes the
// other members' copies on their next pull.
func TestPushAddsNamedFilesAndRemoveKeepsTheCopy(t *testing.T) {
	t.Parallel()
	alice, bob := pushPair(t)
	writeHere(t, alice, "certs/a.pem", "cert")
	if result, err := alice.PushFiles(bg, Env("default"), PushOptions{}); err != nil || len(result.Pushed) != 0 {
		t.Fatalf("push without paths sent a file the environment does not hold: %+v %v", result, err)
	}
	if _, err := alice.PushFiles(bg, Env("default"), PushOptions{Paths: []string{"missing.txt"}}); !apperr.Is(err, apperr.CodeFileMissing) {
		t.Fatalf("pushing a missing file = %v", err)
	}
	if _, err := alice.PushFiles(bg, Env("default"), PushOptions{Paths: []string{"certs/a.pem"}}); err != nil {
		t.Fatal(err)
	}
	if got := statusOf(t, bob)["certs/a.pem"]; got != FileNew {
		t.Fatalf("bob sees %s", got)
	}
	if _, err := bob.PullToFolder(bg, "default", PullOptions{ConfirmAll: true}); err != nil {
		t.Fatal(err)
	}
	if readHere(t, bob, "certs/a.pem") != "cert" {
		t.Fatal("pull did not bring the new file")
	}
	// Someone else's file at a path the environment holds is in the way.
	writeHere(t, alice, "other.txt", "mine")
	if _, err := bob.PushFiles(bg, Env("default"), PushOptions{Paths: []string{"other.txt"}}); !apperr.Is(err, apperr.CodeFileMissing) {
		t.Fatalf("bob pushed a file he does not have: %v", err)
	}
	if err := alice.RemoveFiles(bg, Env("default"), []string{"certs/a.pem"}); err != nil {
		t.Fatal(err)
	}
	if readHere(t, alice, "certs/a.pem") != "cert" {
		t.Fatal("remove deleted the copy here")
	}
	if _, ok := statusOf(t, alice)["certs/a.pem"]; ok {
		t.Fatal("alice still tracks the removed file")
	}
	if got := statusOf(t, bob)["certs/a.pem"]; got != FileRemoved {
		t.Fatalf("bob sees %s", got)
	}
	written, err := bob.PullToFolder(bg, "default", PullOptions{})
	if err != nil || !slices.Equal(written.Files.Removed, []string{"certs/a.pem"}) {
		t.Fatalf("bob's pull = %+v %v", written, err)
	}
	if err := alice.RemoveFiles(bg, Env("default"), []string{"certs/a.pem"}); !apperr.Is(err, apperr.CodeFileMissing) {
		t.Fatalf("removing a removed file = %v", err)
	}
}

func TestFileStatusNamesEveryState(t *testing.T) {
	t.Parallel()
	alice, bob := pushPair(t)
	for _, p := range []string{"changed", "outdated", "diverged", "missing", "untracked"} {
		writeHere(t, alice, p, "base")
		if _, err := alice.PushFiles(bg, Env("default"), PushOptions{Paths: []string{p}}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := bob.PullToFolder(bg, "default", PullOptions{ConfirmAll: true}); err != nil {
		t.Fatal(err)
	}
	writeHere(t, alice, "outdated", "theirs")
	writeHere(t, alice, "diverged", "theirs")
	if _, err := alice.PushFiles(bg, Env("default"), PushOptions{}); err != nil {
		t.Fatal(err)
	}
	writeHere(t, alice, "new", "new")
	if _, err := alice.PushFiles(bg, Env("default"), PushOptions{Paths: []string{"new"}}); err != nil {
		t.Fatal(err)
	}
	writeHere(t, bob, "changed", "mine")
	writeHere(t, bob, "diverged", "mine")
	if err := os.Remove(filepath.Join(bob.RepositoryDir, "missing")); err != nil {
		t.Fatal(err)
	}
	// Bob takes a file enbu did not write for him.
	if err := bob.RemoveFiles(bg, Env("default"), []string{"untracked"}); err != nil {
		t.Fatal(err)
	}
	if _, err := alice.PushFiles(bg, Env("default"), PushOptions{Paths: []string{"untracked"}}); err != nil {
		t.Fatal(err)
	}
	writeHere(t, bob, "untracked", "mine")
	want := map[string]FileCondition{
		".env": FileSynced, "changed": FileChanged, "outdated": FileOutdated, "diverged": FileDiverged,
		"missing": FileMissing, "untracked": FileUntracked, "new": FileNew,
	}
	got := statusOf(t, bob)
	for p, s := range want {
		if got[p] != s {
			t.Errorf("%s: %s, want %s", p, got[p], s)
		}
	}
	if len(got) != len(want) {
		t.Errorf("status = %v", got)
	}
	st, err := bob.FileStatus(bg, "default")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range st.Files {
		if f.Pushable != (f.State == FileChanged || f.State == FileDiverged) {
			t.Errorf("%s (%s): pushable = %v", f.Path, f.State, f.Pushable)
		}
	}
}

// A .env that is not one enbu can read is still a file: a pull saves it, and
// only reading its variables fails.
func TestPullSavesAnEnvFileItCannotRead(t *testing.T) {
	t.Parallel()
	a := filesApp(t)
	if err := a.AddFile(bg, Env(""), ".env", []byte("not a variable\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := a.PullToFolder(bg, "", PullOptions{ConfirmAll: true}); err != nil {
		t.Fatal(err)
	}
	if readHere(t, a, ".env") != "not a variable\n" {
		t.Fatal("the file was not saved as it is")
	}
	if _, err := a.PullEnvironment(bg, ""); !apperr.Is(err, apperr.CodeOutputUnreadable) {
		t.Fatalf("reading its variables = %v", err)
	}
}

// A pull of two heads takes their merge, which no one revision holds; a later
// push still merges against it instead of calling every change a conflict.
func TestPushMergesAgainstAPullOfSeveralHeads(t *testing.T) {
	t.Parallel()
	alice, bob := pushPair(t)
	s, err := alice.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	resource := s.resource("default")
	read, err := s.readResource(bg, resource, false)
	if err != nil {
		s.Close()
		t.Fatal(err)
	}
	for _, secrets := range []map[string]string{{"A": "1"}, {"B": "2"}} {
		if _, err := s.writeState(bg, resource, asEnvContent(secrets), read.parents()); err != nil {
			s.Close()
			t.Fatal(err)
		}
	}
	s.Close()
	for _, a := range []*App{alice, bob} {
		if _, err := a.PullToFolder(bg, "default", PullOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	writeHere(t, bob, ".env", readHere(t, bob, ".env")+"C=3\n")
	if _, err := bob.PushFiles(bg, Env("default"), PushOptions{}); err != nil {
		t.Fatal(err)
	}
	writeHere(t, alice, ".env", readHere(t, alice, ".env")+"D=4\n")
	result, err := alice.PushFiles(bg, Env("default"), PushOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(result.Merged, []string{".env"}) {
		t.Fatalf("push = %+v", result)
	}
	got := listOK(t, bob)
	for k, v := range map[string]string{"A": "1", "B": "2", "C": "3", "D": "4"} {
		if got[k] != v {
			t.Fatalf("variables = %v", got)
		}
	}
}
