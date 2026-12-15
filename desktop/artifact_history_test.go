//go:build fixture

package desktop

import (
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/apperr"
)

func TestArtifactHistoryServiceBindsSelection(t *testing.T) {
	t.Parallel()
	s, a, l := trackedArtifact(t)
	dir, sel := a.RepositoryDir, l.Selection()
	id := strings.Repeat("1", 32)
	if _, err := s.GetArtifactHistory(dir, "wrong", id); !apperr.Is(err, apperr.CodeConflict) {
		t.Fatal(err)
	}
	if _, err := s.GetArtifactHistory(dir, sel, "malformed"); !apperr.Is(err, apperr.CodeInvalidArgument) {
		t.Fatal(err)
	}
	rows, err := s.GetArtifactHistory(dir, sel, id)
	if err != nil || rows.ID != id || len(rows.Versions) != 0 {
		t.Fatal(rows, err)
	}
	if err := s.PushArtifacts(dir, sel); err != nil {
		t.Fatal(err)
	}
	panel, err := s.GetArtifacts(dir, sel)
	if err != nil || len(panel.Files) != 1 {
		t.Fatal(panel, err)
	}
	rows, err = s.GetArtifactHistory(dir, sel, panel.Files[0].ID)
	if err != nil || len(rows.Versions) != 1 || !rows.Versions[0].Current {
		t.Fatal(rows, err)
	}
}
