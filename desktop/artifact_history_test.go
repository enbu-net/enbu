//go:build fixture

package desktop

import (
	"slices"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/app"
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

func TestArtifactHistoryServiceOrdersResolvedConcurrentEdits(t *testing.T) {
	t.Parallel()
	s, a, l := trackedArtifact(t)
	dir, sel := a.RepositoryDir, l.Selection()
	if err := s.PushArtifacts(dir, sel); err != nil {
		t.Fatal(err)
	}
	panel, err := s.GetArtifacts(dir, sel)
	if err != nil || len(panel.Files) != 1 || len(panel.Files[0].Base) != 1 {
		t.Fatal(panel, err)
	}
	id, original := panel.Files[0].ID, panel.Files[0].Base[0]
	var siblings []string
	for _, value := range []string{"local edit", "peer edit"} {
		in, err := app.ObservedEdit(id, []string{original}, false)
		if err != nil {
			t.Fatal(err)
		}
		in.Source = strings.NewReader(value)
		edit, err := a.ArtifactApply(t.Context(), l, []app.ArtifactInput{in})
		if err != nil {
			t.Fatal(err)
		}
		siblings = append(siblings, edit.Commit)
	}
	slices.Sort(siblings)
	before, err := s.GetArtifactHistory(dir, sel, id)
	if err != nil || len(before.Versions) != 3 {
		t.Fatal(before, err)
	}
	if rows := before.Versions; rows[0].Commit != siblings[1] || !rows[0].Current ||
		rows[1].Commit != siblings[0] || !rows[1].Current || rows[2].Commit != original || rows[2].Current {
		t.Fatal("expected both live siblings before their common ancestor", rows)
	}
	if err := s.ResolveArtifactCandidate(dir, sel, id, siblings[0], siblings); err != nil {
		t.Fatal(err)
	}
	panel, err = s.GetArtifacts(dir, sel)
	if err != nil || len(panel.Files) != 1 || len(panel.Files[0].Candidates) != 1 {
		t.Fatal(panel, err)
	}
	history, err := s.GetArtifactHistory(dir, sel, id)
	if err != nil || len(history.Versions) != 4 {
		t.Fatal(history, err)
	}
	if rows := history.Versions; rows[0].Commit != panel.Files[0].Candidates[0].Commit || !rows[0].Current ||
		rows[1].Commit != siblings[1] || rows[1].Current || rows[2].Commit != siblings[0] ||
		rows[2].Current || rows[3].Commit != original || rows[3].Current {
		t.Fatal("expected resolution, deterministic sibling order, then common ancestor", rows)
	}
}
