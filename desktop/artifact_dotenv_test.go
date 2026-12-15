package desktop

import (
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

func TestDotenvEditorRoundTripRejectsStaleFileAndLeavesSharingExplicit(t *testing.T) {
	t.Parallel()
	a := newTestApp(t)
	a.Storage = storagetest.NewMemory()
	s := NewService(a)
	dir := t.TempDir()
	s.repoPath = dir
	if err := s.InitArtifact(dir, artifactSetupStorage); err != nil {
		t.Fatal(err)
	}
	selection, err := s.GetRepoStatus()
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, ".env")
	write := func(text string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	const original = "# sample\nCOLOR='blue' # keep\nREMOVE=gone\n"
	write(original)
	if err := s.TrackDotenvArtifact(dir, selection.Artifact, ".env"); err != nil {
		t.Fatal(err)
	}
	view, err := s.GetArtifacts(dir, selection.Artifact)
	if err != nil || len(view.Files) != 1 || view.Files[0].Mode != artifact.Dotenv {
		t.Fatalf("dotenv mode not tracked: %v", err)
	}
	id := view.Files[0].ID
	read := func() string {
		t.Helper()
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	doc, err := s.ReadArtifactDotenv(dir, selection.Artifact, id, ".env")
	if err != nil || len(doc.Entries) != 2 || doc.Entries[0].Value != "blue" {
		t.Fatalf("initial working copy unavailable: %v", err)
	}
	entries := doc.Entries[:1]
	entries[0].Value = "red"
	add := entries[0]
	add.Key, add.Value = "ADD", "value # literal"
	entries = append(entries, add)
	write(original + "# externally edited\n")
	if err := s.SaveArtifactDotenv(dir, selection.Artifact, id, ".env", doc.Revision, entries); !apperr.Is(err, apperr.CodeDotenvChanged) {
		t.Fatalf("stale edit did not return a conflict: %v", err)
	}
	if read() != original+"# externally edited\n" {
		t.Fatal("stale edit changed the working file")
	}
	doc, err = s.ReadArtifactDotenv(dir, selection.Artifact, id, ".env")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SaveArtifactDotenv(dir, selection.Artifact, id, ".env", doc.Revision, entries); err != nil {
		t.Fatal(err)
	}
	if got := read(); got != "# sample\nCOLOR='red' # keep\n# externally edited\nADD=\"value # literal\"\n" {
		t.Fatalf("unexpected saved layout: %q", got)
	}
	view, err = s.GetArtifacts(dir, selection.Artifact)
	if err != nil || len(view.Files) != 1 || view.Files[0].Versions != 0 {
		t.Fatalf("saving should not publish: %v", err)
	}
	if err := s.PushArtifacts(dir, selection.Artifact); err != nil {
		t.Fatal(err)
	}
	view, err = s.GetArtifacts(dir, selection.Artifact)
	if err != nil || len(view.Files) != 1 || len(view.Files[0].Candidates) != 1 || view.Files[0].Candidates[0].Metadata.Mode != artifact.Dotenv {
		t.Fatalf("encrypted publication lost dotenv merge mode: %v", err)
	}
	if _, err := hex.DecodeString(view.Files[0].ID); err != nil {
		t.Fatal(err)
	}
}
