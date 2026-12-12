package desktop

import (
	"testing"

	"github.com/enbu-net/enbu/pkg/apperr"
)

func newInitService(t *testing.T, dir string) *Service {
	t.Helper()
	a := newTestApp(t)
	s := NewService(a)
	s.repoPath = dir
	return s
}

func TestSuggestStorageNeedsGitHubOriginOrLogin(t *testing.T) {
	t.Parallel()
	s := newInitService(t, t.TempDir())
	s.app.TokenProvider = nil
	if _, err := s.SuggestStorage(); !apperr.Is(err, apperr.CodeNotAuthenticated) {
		t.Fatalf("suggest: %v", err)
	}
}

func TestSuggestStorageFromGitHubOrigin(t *testing.T) {
	t.Parallel()
	s := newInitService(t, newGitRepo(t))
	if got, err := s.SuggestStorage(); err != nil || got != "oci://ghcr.io/octo/hello-enbu" {
		t.Fatalf("suggest: %q %v", got, err)
	}
}
