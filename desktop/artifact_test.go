//go:build fixture

package desktop

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

func TestArtifactPanelTracksOnlyShownRepository(t *testing.T) {
	t.Parallel()
	a := newTestApp(t)
	dir := t.TempDir()
	a.RepositoryDir = dir
	loc, err := a.ArtifactInit(t.Context(), "local:///"+strings.TrimPrefix(filepath.ToSlash(t.TempDir()), "/"))
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(loc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, app.ArtifactDescriptor), data, 0600); err != nil {
		t.Fatal(err)
	}
	s := NewService(a)
	s.repoPath = dir
	const name = "config.txt"
	if err := os.WriteFile(filepath.Join(dir, name), []byte("local"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.TrackArtifact(dir, "stale", name); !apperr.Is(err, apperr.CodeConflict) {
		t.Fatal(err)
	}
	sel := loc.Selection()
	if err := s.TrackArtifact(dir, sel, name); err != nil {
		t.Fatal(err)
	}
	if err := s.PushArtifacts(dir, sel); err != nil {
		t.Fatal(err)
	}
	panel, err := s.GetArtifacts(dir, sel)
	if err != nil || len(panel.Files) != 1 || panel.Files[0].Versions != 1 || panel.Files[0].State != "unchanged" {
		t.Fatal(panel, err)
	}
	if err := s.PullArtifact(dir, sel, "bad-id", name); !apperr.Is(err, apperr.CodeInvalidArgument) {
		t.Fatal(err)
	}
	if err := s.PullArtifact(dir, sel, panel.Files[0].ID, "other"); err == nil {
		t.Fatal("moved a tracked path")
	}
	if err := s.PullArtifact(dir, sel, panel.Files[0].ID, name); err != nil {
		t.Fatal(err)
	}
	if err := s.PushArtifacts(t.TempDir(), sel); !apperr.Is(err, apperr.CodeConflict) {
		t.Fatal(err)
	}
}

func TestArtifactScreenResolvesOnlyReviewedBranches(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store := storagetest.NewMemory()
	a, other := newTestApp(t), newTestApp(t)
	a.RepositoryDir = t.TempDir()
	other.Storage, other.Identities = store, a.Identities
	a.Storage = store
	loc, err := a.ArtifactInit(ctx, "s3://artifact-screen")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(loc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(a.RepositoryDir, app.ArtifactDescriptor), raw, 0600); err != nil {
		t.Fatal(err)
	}
	// Two administrators prepare different baselines from one Control.
	a.Storage = storagetest.Wrap(store, storagetest.Hooks{Publish: func(ctx context.Context, next storage.Store, o storage.Object) error {
		if o.Kind == storage.ArtifactControl {
			if _, err := other.ArtifactPreparePrune(ctx, loc); err != nil {
				t.Fatal(err)
			}
		}
		return next.Publish(ctx, o)
	}})
	if _, err := a.ArtifactPreparePrune(ctx, loc); err == nil {
		t.Fatal("expected concurrent Controls")
	}
	a.Storage = store
	s := NewService(a)
	dir, selection := a.RepositoryDir, loc.Selection()
	s.repoPath = dir
	view, err := s.GetArtifacts(dir, selection)
	if err != nil || len(view.Branches) != 2 || len(view.Files) != 0 {
		t.Fatal(view, err)
	}
	heads := []string{view.Branches[0].Head, view.Branches[1].Head}
	if err := s.ResolveArtifactControl(dir, selection, heads[0], heads[:1]); !apperr.Is(err, apperr.CodeConflict) {
		t.Fatal(err)
	}
	if err := s.ResolveArtifactControl(dir, "stale", heads[0], heads); !apperr.Is(err, apperr.CodeConflict) {
		t.Fatal(err)
	}
	if err := s.ResolveArtifactControl(dir, selection, heads[1], heads); err != nil {
		t.Fatal(err)
	}
	resolved, err := s.GetArtifacts(dir, selection)
	if err != nil || len(resolved.Branches) != 0 {
		t.Fatal(resolved, err)
	}
	if err := s.ResolveArtifactControl(dir, selection, heads[0], heads); !apperr.Is(err, apperr.CodeConflict) {
		t.Fatal(err)
	}
}

func trackedArtifact(t *testing.T) (*Service, *app.App, app.ArtifactLocation) {
	t.Helper()
	a := newTestApp(t)
	a.RepositoryDir = t.TempDir()
	a.Storage = storagetest.NewMemory()
	loc, err := a.ArtifactInit(t.Context(), "s3://tracked-artifact")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(loc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(a.RepositoryDir, app.ArtifactDescriptor), raw, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(a.RepositoryDir, "config.txt"), []byte("first"), 0600); err != nil {
		t.Fatal(err)
	}
	s := NewService(a)
	s.repoPath = a.RepositoryDir
	if err := s.TrackArtifact(a.RepositoryDir, loc.Selection(), "config.txt"); err != nil {
		t.Fatal(err)
	}
	return s, a, loc
}

func TestArtifactUntrackRequiresCurrentMappingAndBase(t *testing.T) {
	t.Parallel()
	s, a, l := trackedArtifact(t)
	dir, sel := a.RepositoryDir, l.Selection()
	panel, err := s.GetArtifacts(dir, sel)
	if err != nil || len(panel.Files) != 1 {
		t.Fatal(panel, err)
	}
	f := panel.Files[0]
	if err := s.RemoveArtifact(dir, "stale", f.ID, f.Path, nil); !apperr.Is(err, apperr.CodeConflict) {
		t.Fatal(err)
	}
	if err := s.RemoveArtifact(dir, sel, f.ID, f.Path, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.TrackArtifact(dir, sel, f.Path); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveArtifact(dir, sel, f.ID, f.Path, nil); !apperr.Is(err, apperr.CodeConflict) {
		t.Fatal(err)
	}
	if err := s.PushArtifacts(dir, sel); err != nil {
		t.Fatal(err)
	}
	panel, err = s.GetArtifacts(dir, sel)
	if err != nil || len(panel.Files) != 1 || len(panel.Files[0].Base) != 1 {
		t.Fatal(panel, err)
	}
	f = panel.Files[0]
	if err := s.RemoveArtifact(dir, sel, f.ID, f.Path, nil); !apperr.Is(err, apperr.CodeConflict) {
		t.Fatal(err)
	}
	if err := s.RemoveArtifact(dir, sel, f.ID, f.Path, f.Base); err != nil {
		t.Fatal(err)
	}
	panel, err = s.GetArtifacts(dir, sel)
	if err != nil || len(panel.Files) != 0 {
		t.Fatal(panel, err)
	}
	data, err := os.ReadFile(filepath.Join(dir, f.Path))
	if err != nil || string(data) != "first" {
		t.Fatal(err)
	}
}

func TestArtifactRemovePreservesConcurrentEditAndLocalChanges(t *testing.T) {
	t.Parallel()
	s, a, l := trackedArtifact(t)
	dir, sel := a.RepositoryDir, l.Selection()
	if err := s.PushArtifacts(dir, sel); err != nil {
		t.Fatal(err)
	}
	panel, err := s.GetArtifacts(dir, sel)
	if err != nil || len(panel.Files) != 1 {
		t.Fatal(panel, err)
	}
	f := panel.Files[0]
	other := newTestApp(t)
	other.RepositoryDir, other.Identities, other.Storage = t.TempDir(), a.Identities, a.Storage
	if _, err := other.ArtifactPull(t.Context(), l, []string{f.Path}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(other.RepositoryDir, f.Path), []byte("concurrent"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := other.ArtifactPush(t.Context(), l); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, f.Path), []byte("unsent"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveArtifact(dir, sel, f.ID, f.Path, f.Base); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, f.Path))
	if err != nil || string(data) != "unsent" {
		t.Fatal(err)
	}
	panel, err = s.GetArtifacts(dir, sel)
	if err != nil || len(panel.Files) != 1 || panel.Files[0].ID != f.ID || panel.Files[0].State != "remote" || panel.Files[0].Versions != 1 {
		t.Fatal(panel, err)
	}
	assertArtifactResolution(t, s, dir, sel, panel.Files[0])
}

func assertArtifactResolution(t *testing.T, s *Service, dir, sel string, row app.ArtifactRow) {
	t.Helper()
	if len(row.Candidates) != 2 {
		t.Fatalf("expected edit and deletion, got %v", row.Candidates)
	}
	var reviewed []string
	var edit string
	for i := range row.Candidates {
		c := &row.Candidates[i]
		reviewed = append(reviewed, c.Commit)
		if c.Metadata != nil {
			if c.Metadata.Name != row.Path || c.Size != uint64(len("concurrent")) {
				t.Fatal(c)
			}
			edit = c.Commit
		}
	}
	if edit == "" {
		t.Fatal("missing live edit")
	}
	if err := s.ResolveArtifactCandidate(dir, "stale", row.ID, edit, reviewed); !apperr.Is(err, apperr.CodeConflict) {
		t.Fatal(err)
	}
	if err := s.ResolveArtifactCandidate(dir, sel, row.ID, edit, []string{edit}); err == nil {
		t.Fatal("accepted incomplete review")
	}
	if err := s.ResolveArtifactCandidate(dir, sel, row.ID, edit, reviewed); err != nil {
		t.Fatal(err)
	}
	if err := s.ResolveArtifactCandidate(dir, sel, row.ID, edit, reviewed); err == nil {
		t.Fatal("replayed obsolete review")
	}
	panel, err := s.GetArtifacts(dir, sel)
	if err != nil || len(panel.Files) != 1 || len(panel.Files[0].Candidates) != 1 || panel.Files[0].Candidates[0].Metadata == nil {
		t.Fatal(panel, err)
	}
	data, err := os.ReadFile(filepath.Join(dir, row.Path))
	if err != nil || string(data) != "unsent" {
		t.Fatal(err)
	}
}

func TestArtifactRecoveryPreviewDoesNotPublish(t *testing.T) {
	t.Parallel()
	s, a, l := trackedArtifact(t)
	ctx, dir, sel := t.Context(), a.RepositoryDir, l.Selection()
	other := newTestApp(t)
	other.Identities, other.Storage = a.Identities, a.Storage
	request, err := a.ArtifactQueue(ctx, l, []app.ArtifactInput{{ID: artifact.ID{1}, Metadata: artifact.Metadata{
		Name: "pending.txt", Mode: artifact.Opaque, MediaType: "text/plain", Tags: []string{}, Annotations: map[string]string{},
	}, Source: strings.NewReader("saved")}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.ArtifactPreparePrune(ctx, l); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PreviewArtifactRecovery(dir, "stale", request.Commit); !apperr.Is(err, apperr.CodeConflict) {
		t.Fatal(err)
	}
	if _, err := s.PreviewArtifactRecovery(dir, sel, "invalid"); !apperr.Is(err, apperr.CodeInvalidArgument) {
		t.Fatal(err)
	}
	preview, err := s.PreviewArtifactRecovery(dir, sel, request.Commit)
	if err != nil || preview.Commit != request.Commit || len(preview.Changes) != 1 || preview.Changes[0].Name != "pending.txt" || preview.Changes[0].Size != 5 {
		t.Fatal(preview, err)
	}
	panel, err := s.GetArtifacts(dir, sel)
	if err != nil || len(panel.Recovery) != 1 || panel.Recovery[0] != request.Commit {
		t.Fatal(panel, err)
	}
	if err := s.RecoverArtifact(dir, sel, request.Commit); err != nil {
		t.Fatal(err)
	}
	panel, err = s.GetArtifacts(dir, sel)
	if err != nil || len(panel.Recovery) != 0 {
		t.Fatal(panel, err)
	}
}
