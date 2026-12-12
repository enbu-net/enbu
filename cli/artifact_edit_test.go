package cli

import (
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/artifact"
)

// An edit and a delete which both observed the original version.
type artifactReview struct {
	a                       *app.App
	loc                     app.ArtifactLocation
	id, base, edit, deleted string
}

func newArtifactReview(t *testing.T) artifactReview {
	t.Helper()
	first := artifactRunInput(1, "original", "first")
	a, loc, initial := artifactRunProject(t, first)
	id := hex.EncodeToString(first.ID[:])
	apply := func(change app.ArtifactInput) string {
		t.Helper()
		base := artifact.Version{Artifact: first.ID}
		if err := parseArtifactHex(base.Commit[:], initial.Commit); err != nil {
			t.Fatal(err)
		}
		change.Observed = []artifact.Version{base}
		result, err := a.ArtifactApply(t.Context(), loc, []app.ArtifactInput{change})
		if err != nil {
			t.Fatal(err)
		}
		return result.Commit
	}
	edit := apply(artifactRunInput(1, "renamed", "edited"))
	deleted := apply(app.ArtifactInput{ID: first.ID})
	return artifactReview{a: a, loc: loc, id: id, base: initial.Commit, edit: edit, deleted: deleted}
}

func (r *artifactReview) resolve(t *testing.T, args ...string) error {
	t.Helper()
	cmd := append([]string{"resolve", r.id}, args...)
	_, _, err := run(t, r.a, "", append(cmd, "--base", r.edit, "--base", r.deleted)...)
	return err
}

func TestArtifactResolveTakesReviewedEditOrDeletion(t *testing.T) {
	t.Parallel()
	for _, choice := range []string{"edit", "delete"} {
		t.Run(choice, func(t *testing.T) {
			t.Parallel()
			r := newArtifactReview(t)
			selected := r.edit
			if choice == "delete" {
				selected = r.deleted
			}
			if err := r.resolve(t, "--take", selected); err != nil {
				t.Fatal(err)
			}
			if err := r.resolve(t, "--take", selected); !errors.Is(err, artifact.ErrConflict) {
				t.Fatal("expected stale review to fail", err)
			}
			view, err := r.a.ArtifactQuery(t.Context(), r.loc)
			if err != nil || len(view.Artifacts) != 1 || len(view.Artifacts[0].Candidates) != 1 {
				t.Fatal(view, err)
			}
			value := view.Artifacts[0].Candidates[0]
			if choice == "delete" {
				if value.Metadata != nil {
					t.Fatal("lost the chosen deletion")
				}
				return
			}
			if value.Metadata == nil || value.Metadata.Name != "renamed" {
				t.Fatal("lost the chosen metadata")
			}
			if out, _, err := run(t, r.a, "", "export", r.id); err != nil || out != "edited" {
				t.Fatal(out, err)
			}
		})
	}
}

func TestArtifactResolveRequiresExplicitUnambiguousChoice(t *testing.T) {
	t.Parallel()
	r := newArtifactReview(t)
	const file = "merged"
	if err := os.WriteFile(filepath.Join(r.a.RepositoryDir, file), []byte("combined"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{}, {""}, {"--take", ""}, {"--take", r.base}, {"--take", r.edit, "--take", r.deleted},
		{file, "--take", r.edit}, {"--take", r.edit, "--name", "override"},
	} {
		if err := r.resolve(t, args...); err == nil {
			t.Fatalf("accepted resolve arguments %q", args)
		}
	}
	for _, args := range [][]string{
		{"push", r.id, "", "--base", r.edit},
		{"push", r.id, file, "--base", r.edit, "--base", r.deleted},
		{"push", "--base", r.edit, "--base", r.deleted},
		{"resolve", r.id, "--take", r.edit, "--base", r.edit},
		{"resolve", r.id, "--take", r.edit, "--base", r.edit, "--base", r.edit},
	} {
		if _, _, err := run(t, r.a, "", args...); err == nil {
			t.Fatalf("accepted %q", args)
		}
	}
	if err := r.resolve(t, file); err != nil {
		t.Fatal("failed to resolve from a file after rejecting invalid arguments", err)
	}
	if out, _, err := run(t, r.a, "", "export", r.id); err != nil || out != "combined" {
		t.Fatal(out, err)
	}
}
