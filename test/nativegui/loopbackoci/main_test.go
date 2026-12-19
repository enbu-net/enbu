//go:build nativeguifixture

package main

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/enbu-net/enbu/pkg/config"
)

func prepareFixture(t *testing.T) (workspace, profile string) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "isolated fixture")
	workspace, profile = filepath.Join(root, "close-workspace"), filepath.Join(root, "profile")
	for _, path := range []string{workspace, profile} {
		if err := os.MkdirAll(path, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(workspace, "enbu.artifact.json"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return workspace, profile
}

func TestPreselectWritesProductionGUIConfigWithoutReplacing(t *testing.T) {
	t.Parallel()
	workspace, profile := prepareFixture(t)
	if err := preselect(workspace, profile); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(profile, "enbu")
	cfg, err := config.LoadGUI(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SelectedRepo != workspace || !reflect.DeepEqual(cfg.RepoHistory, []string{workspace}) {
		t.Fatalf("unexpected fixture GUI selection: %+v", cfg)
	}
	path := filepath.Join(dir, "gui.toml")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := preselect(workspace, profile); err == nil {
		t.Fatal("preselect unexpectedly replaced an existing selection")
	}
	after, err := os.ReadFile(path)
	if err != nil || string(after) != string(before) {
		t.Fatal("refusal changed the existing fixture selection")
	}
}

func TestPreselectRejectsOtherProfileAndMissingDescriptor(t *testing.T) {
	t.Parallel()
	workspace, profile := prepareFixture(t)
	_, unrelated := prepareFixture(t)
	if err := preselect(workspace, unrelated); err == nil {
		t.Fatal("preselect accepted an unrelated profile")
	}
	if _, err := os.Stat(filepath.Join(unrelated, "enbu")); !os.IsNotExist(err) {
		t.Fatal("unrelated profile changed")
	}
	if err := os.Remove(filepath.Join(workspace, "enbu.artifact.json")); err != nil {
		t.Fatal(err)
	}
	if err := preselect(workspace, profile); err == nil {
		t.Fatal("preselect accepted a workspace without a descriptor")
	}
	if _, err := os.Stat(filepath.Join(profile, "enbu")); !os.IsNotExist(err) {
		t.Fatal("invalid workspace changed the profile")
	}
}
