package cli

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/app/apptest"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

func TestArtifactRecoverPreviewCommand(t *testing.T) {
	t.Parallel()
	a := &app.App{RepositoryDir: t.TempDir(), DataDir: t.TempDir(), Identities: &apptest.Identities{}, Storage: storagetest.NewMemory()}
	loc, err := a.InitArtifactRepository(t.Context(), filepath.Join(a.RepositoryDir, artifactDescriptor), "s3://artifact-tests")
	if err != nil {
		t.Fatal(err)
	}
	const body = "do not print this value"
	meta := artifact.Metadata{Name: "file.txt", Mode: artifact.Text, Tags: []string{}, Annotations: map[string]string{}}
	item, err := a.ArtifactQueue(t.Context(), loc, []app.ArtifactInput{{ID: artifact.ID{1}, Metadata: meta, Source: bytes.NewBufferString(body)}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.ArtifactPreparePrune(t.Context(), loc); err != nil {
		t.Fatal(err)
	}
	out, _, err := run(t, a, "", "artifact", "recover", item.Commit, "--preview")
	if err != nil || strings.Contains(out, body) {
		t.Fatal("preview failed or printed file contents", err)
	}
	var response struct {
		Data app.ArtifactRecoveryPreview `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &response); err != nil {
		t.Fatal(err)
	}
	p := response.Data
	if p.Commit != item.Commit || len(p.Changes) != 1 || p.Changes[0].Name != meta.Name || p.Changes[0].Size != uint64(len(body)) {
		t.Fatal(p)
	}
	if _, _, err := run(t, a, "", "artifact", "recover", item.Commit); err != nil {
		t.Fatal(err)
	}
	view, err := a.ArtifactQuery(t.Context(), loc)
	if err != nil || len(view.Recovery) != 0 || len(view.Artifacts) != 1 {
		t.Fatal(view, err)
	}
}
