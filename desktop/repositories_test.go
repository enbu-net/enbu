package desktop

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/apperr"
)

func TestBrowseRepositoryCancellationKeepsTheSelection(t *testing.T) {
	t.Parallel()
	s := NewService(newTestApp(t))
	s.ctx = context.Background()
	s.repoPath = "existing"
	s.pickDir = func(context.Context) (string, error) { return "", nil }
	info, err := s.BrowseRepository()
	if err != nil || info.Path != "" || s.repoPath != "existing" {
		t.Fatalf("cancel returned %+v %v, selected %q", info, err, s.repoPath)
	}
}
func TestBrowseRepositoryStillReportsPickerFailures(t *testing.T) {
	t.Parallel()
	s := NewService(newTestApp(t))
	s.ctx = context.Background()
	s.repoPath = "existing"
	s.pickDir = func(context.Context) (string, error) { return "", errors.New("synthetic native failure") }
	_, err := s.BrowseRepository()
	if !apperr.Is(err, apperr.CodeInternal) || s.repoPath != "existing" {
		t.Fatalf("failure returned %v, selected %q", err, s.repoPath)
	}
}

func TestUnreadableRepositoryDoesNotReplaceSelection(t *testing.T) {
	t.Parallel()
	for _, alreadyOpen := range []bool{false, true} {
		name := "first selection"
		if alreadyOpen {
			name = "switching from an open folder"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a := newTestApp(t)
			s := NewService(a)
			var before RepoInfo
			if alreadyOpen {
				var err error
				before, err = s.SelectRepository(t.TempDir())
				if err != nil {
					t.Fatal(err)
				}
			}

			bad := t.TempDir()
			if err := os.WriteFile(filepath.Join(bad, app.ArtifactDescriptor), []byte("{"), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := s.SelectRepository(bad); err == nil {
				t.Fatal("malformed descriptor was accepted")
			}
			for _, instance := range []*Service{s, NewService(a)} {
				after, err := instance.GetRepoStatus()
				if err != nil || after.Path != before.Path {
					t.Fatalf("failed selection changed the active folder: %+v, %v", after, err)
				}
			}
		})
	}
}
