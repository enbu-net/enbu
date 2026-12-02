package desktop

import (
	"context"
	"errors"
	"testing"

	"github.com/enbu-net/enbu/app"

	"github.com/enbu-net/enbu/pkg/config"
	gitprovider "github.com/enbu-net/enbu/pkg/provider/git"
)

type cancelingInspector struct{ cancel context.CancelFunc }

func (g cancelingInspector) Inspect(_ context.Context, path string) (gitprovider.Repository, error) {
	g.cancel()
	return gitprovider.Repository{Root: path}, nil
}

func TestCanceledSelectionDoesNotPersist(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	a := newTestApp(t)
	a.RepositoryDir = t.TempDir()
	original := a.RepositoryDir
	a.Git = cancelingInspector{cancel}
	s := NewService(a)
	s.ctx = ctx
	if _, err := s.SelectRepository(t.TempDir()); err == nil {
		t.Fatalf("selection error = %v", err)
	}
	if a.RepositoryDir != original {
		t.Fatal("canceled selection changed application workspace")
	}
	gui, err := config.LoadGUI(a.DataDir)
	if err == nil && gui.SelectedRepo != "" {
		t.Fatal("canceled selection persisted a workspace")
	}
}

func TestCanceledRepositoryCallDoesNotRun(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	s := NewService(newTestApp(t))
	s.ctx = ctx
	original := s.app.RepositoryDir
	cancel()
	called := false
	_, err := withRepoPathResult(s, t.TempDir(), func(*app.App) (int, error) {
		called = true
		return 1, nil
	})
	if !errors.Is(err, context.Canceled) || called || s.app.RepositoryDir != original {
		t.Fatalf("canceled call: called=%t err=%v", called, err)
	}
}

func TestCanceledRemovalPreservesSelection(t *testing.T) {
	t.Parallel()
	path := t.TempDir()
	a := newTestApp(t)
	if err := config.SaveGUI(a.DataDir, &config.GUIConfig{SelectedRepo: path, RepoHistory: []string{path}}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	s := NewService(a)
	s.ctx = ctx
	cancel()
	if err := s.RemoveRepository(path); err == nil {
		t.Fatalf("removal error = %v", err)
	}
	gui, err := config.LoadGUI(a.DataDir)
	if err != nil || gui.SelectedRepo != path || len(gui.RepoHistory) != 1 {
		t.Fatalf("canceled removal changed selection: %+v err=%v", gui, err)
	}
}

// A long operation holds nothing up: selecting another repository while it
// runs succeeds, and the operation stays in the repository it started in.
func TestSelectionDoesNotWaitForAnOperation(t *testing.T) {
	t.Parallel()
	a := newTestApp(t)
	first, second := t.TempDir(), t.TempDir()
	s := NewService(a)
	if _, err := s.SelectRepository(first); err != nil {
		t.Fatal(err)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	done := make(chan string, 1)
	go func() {
		dir, _ := withRepoResult(s, func(a *app.App) (string, error) {
			close(entered)
			<-release
			return a.RepositoryDir, nil
		})
		done <- dir
	}()
	<-entered
	if _, err := s.SelectRepository(second); err != nil {
		t.Fatal(err)
	}
	close(release)
	if dir := <-done; dir != first {
		t.Fatalf("the operation ran in %s, want %s", dir, first)
	}
	if got := s.selectedRepository(); got != second {
		t.Fatalf("selected %s, want %s", got, second)
	}
}
