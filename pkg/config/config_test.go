package config

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestFindNearestProject(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	child := filepath.Join(root, "child")
	if err := os.Mkdir(child, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(dir, name string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(root, "enbu.toml")
	if got, err := FindProject(child); err == nil {
		t.Fatalf("unexpected project %q", got)
	}
	for _, dir := range []string{root, child} {
		write(dir, FileName)
		if got, err := FindProject(child); err != nil || got != dir {
			t.Fatalf("found %q, want %q: %v", got, dir, err)
		}
	}
}

func TestRunApprovalsAreLocalToOneWorkspace(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cfg := &LocalConfig{RunNames: map[string][]string{"genesis scope artifact": {"USER"}}}
	if err := SaveLocalStateTo(dir, "one", cfg); err != nil {
		t.Fatal(err)
	}
	if got, err := LoadLocalStateFrom(dir, "one"); err != nil || !reflect.DeepEqual(got, cfg) {
		t.Fatalf("round trip: %v, %v", got, err)
	}
	if got, err := LoadLocalStateFrom(dir, "two"); err != nil || len(got.RunNames) != 0 {
		t.Fatalf("unrelated workspace: %v, %v", got, err)
	}
}

func TestGitHubRemote(t *testing.T) {
	t.Parallel()
	for _, remote := range []string{"git@github.com:team/repo.git", "https://github.com/team/repo", "ssh://git@github.com/team/repo.git"} {
		if owner, repo, err := ParseGitHubRemote(remote); err != nil || owner != "team" || repo != "repo" {
			t.Fatal(remote, owner, repo, err)
		}
	}
	for _, remote := range []string{"git@other:team/repo", "https://github.com/team/", "https://github.com/a/b/c"} {
		if _, _, err := ParseGitHubRemote(remote); err == nil {
			t.Fatal(remote)
		}
	}
}
