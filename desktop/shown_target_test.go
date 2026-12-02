package desktop

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/app/apptest"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/storage"
)

// secondWorkspace founds another workspace that s's device is a member of, in
// its own repository, the way a person has two projects open in the app.
func secondWorkspace(t *testing.T, s *Service) string {
	t.Helper()
	dir, storageDir := t.TempDir(), t.TempDir()
	cfg := config.NewProject()
	cfg.Storage = "local:///" + strings.TrimPrefix(filepath.ToSlash(storageDir), "/")
	if err := config.SaveProjectTo(dir, cfg); err != nil {
		t.Fatal(err)
	}
	if err := apptest.Control(context.Background(), storage.NewLocal(storageDir), dir, s.app.Identities); err != nil {
		t.Fatal(err)
	}
	return dir
}

func selectRepo(s *Service, dir string) {
	s.repoMu.Lock()
	defer s.repoMu.Unlock()
	s.repoPath = dir
	s.app.RepositoryDir = dir // for tests that call the app directly
}

func valueOf(t *testing.T, s *Service, key string) string {
	t.Helper()
	got, err := s.ListVariables("default", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range got.Files[0].Variables {
		if item.Key == key {
			return item.Value
		}
	}
	return ""
}

// The screen of repository A stays up while the selection already moved to B
// (the reply to SelectRepository has not arrived yet). A save from that screen
// must not reach B.
func TestSecretChangesFromAScreenOfAnotherRepositoryWriteNothing(t *testing.T) {
	t.Parallel()
	f := newMembersFixture(t)
	s := f.alice
	a := s.repoPath
	b := secondWorkspace(t, s)
	if err := addShown(t, s, "default", "KEY", "original-a"); err != nil {
		t.Fatal(err)
	}
	if err := addShown(t, s, "default", "GONE", "kept-a"); err != nil {
		t.Fatal(err)
	}
	repoA, targetA := shown(t, s, "default")
	selectRepo(s, b)
	if err := addShown(t, s, "default", "KEY", "original-b"); err != nil {
		t.Fatal(err)
	}
	if err := addShown(t, s, "default", "GONE", "kept-b"); err != nil {
		t.Fatal(err)
	}
	_, targetB := shown(t, s, "default")

	for name, change := range map[string]func(string, app.EnvironmentTarget) error{
		"add": func(repo string, target app.EnvironmentTarget) error {
			return s.AddVariable(repo, target, "", "NEW", "draft")
		},
		"edit": func(repo string, target app.EnvironmentTarget) error {
			return s.EditVariable(repo, target, "", "KEY", "draft")
		},
		"delete": func(repo string, target app.EnvironmentTarget) error {
			return s.DeleteVariable(repo, target, "", "GONE")
		},
	} {
		// The stale screen of A, and a repository path that names B with A's workspace.
		if err := change(repoA, targetA); !apperr.Is(err, apperr.CodeConflict) {
			t.Fatalf("%s from the screen of A: %v", name, err)
		}
		if err := change(b, targetA); !apperr.Is(err, apperr.CodeConflict) {
			t.Fatalf("%s with A's workspace in B: %v", name, err)
		}
	}
	if got := valueOf(t, s, "KEY"); got != "original-b" {
		t.Fatalf("B's KEY = %q, want original-b", got)
	}
	if got := valueOf(t, s, "GONE"); got != "kept-b" {
		t.Fatalf("B's GONE = %q, want kept-b", got)
	}
	if got := valueOf(t, s, "NEW"); got != "" {
		t.Fatalf("B got NEW = %q", got)
	}
	if err := s.EditVariable(b, targetB, "", "KEY", "edited-b"); err != nil {
		t.Fatalf("edit from the screen of B: %v", err)
	}
	selectRepo(s, a)
	if got := valueOf(t, s, "KEY"); got != "original-a" {
		t.Fatalf("A's KEY = %q, want original-a", got)
	}
}

// An environment deleted and created again under the same name is another
// environment: a save from a screen of the old one must not change the new one.
func TestSecretChangesToARecreatedEnvironmentWriteNothing(t *testing.T) {
	t.Parallel()
	f := newMembersFixture(t)
	s := f.alice
	if err := s.CreateEnvironment("staging"); err != nil {
		t.Fatal(err)
	}
	if err := addShown(t, s, "staging", "KEY", "old"); err != nil {
		t.Fatal(err)
	}
	repo, old := shown(t, s, "staging")
	if err := s.SwitchEnvironment("default"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DeleteEnvironment("staging", false); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateEnvironment("staging"); err != nil {
		t.Fatal(err)
	}
	if err := addShown(t, s, "staging", "KEY", "new"); err != nil {
		t.Fatal(err)
	}
	if err := s.EditVariable(repo, old, "", "KEY", "draft-of-old"); !apperr.Is(err, apperr.CodeConflict) {
		t.Fatalf("edit of the old staging: %v", err)
	}
	if err := s.DeleteVariable(repo, old, "", "KEY"); !apperr.Is(err, apperr.CodeConflict) {
		t.Fatalf("delete in the old staging: %v", err)
	}
	if err := s.AddVariable(repo, old, "", "OTHER", "draft-of-old"); !apperr.Is(err, apperr.CodeConflict) {
		t.Fatalf("add to the old staging: %v", err)
	}
	got, err := s.ListVariables("staging", "")
	if err != nil || len(got.Files[0].Variables) != 1 || got.Files[0].Variables[0].Value != "new" {
		t.Fatalf("new staging = %+v, %v", got, err)
	}
	if err := s.EditVariable(repo, app.EnvironmentTarget{}, "", "KEY", "x"); !apperr.Is(err, apperr.CodeInvalidArgument) {
		t.Fatalf("edit without a target: %v", err)
	}
}

// Without the workspace it showed, a frontend's write would go to whatever
// environment has the name now: every write refuses it and writes nothing.
func TestWritesRefuseATargetWithoutTheShownWorkspace(t *testing.T) {
	t.Parallel()
	f := newMembersFixture(t)
	s := f.alice
	if err := addShown(t, s, "default", "KEY", "original"); err != nil {
		t.Fatal(err)
	}
	repo, full := shown(t, s, "default")
	before, err := s.ListVariables("default", "")
	if err != nil {
		t.Fatal(err)
	}
	writes := map[string]func(app.EnvironmentTarget) error{
		"AddVariable":    func(target app.EnvironmentTarget) error { return s.AddVariable(repo, target, "", "NEW", "v") },
		"EditVariable":   func(target app.EnvironmentTarget) error { return s.EditVariable(repo, target, "", "KEY", "changed") },
		"DeleteVariable": func(target app.EnvironmentTarget) error { return s.DeleteVariable(repo, target, "", "KEY") },
		"AddFile":        func(target app.EnvironmentTarget) error { return s.AddFile(repo, target, "a.txt", "YQ==") },
		"PushFiles": func(target app.EnvironmentTarget) error {
			_, err := s.PushFiles(repo, target, nil, false)
			return err
		},
		"RemoveFiles": func(target app.EnvironmentTarget) error { return s.RemoveFiles(repo, target, []string{"a.txt"}) },
	}
	for name, write := range writes {
		for _, target := range []app.EnvironmentTarget{app.Env("default"), {}, {WorkspaceID: full.WorkspaceID}} {
			if err := write(target); !apperr.Is(err, apperr.CodeInvalidArgument) {
				t.Errorf("%s(%+v) = %v, want invalid_argument", name, target, err)
			}
		}
	}
	after, err := s.ListVariables("default", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(after.Files[0].Variables) != len(before.Files[0].Variables) || valueOf(t, s, "KEY") != "original" {
		t.Fatalf("a refused write changed the environment: %+v", after.Files[0].Variables)
	}
}
