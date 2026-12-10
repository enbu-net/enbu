package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/app/apptest"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

func TestArtifactCommandLifecycle(t *testing.T) {
	t.Parallel()
	a := &app.App{RepositoryDir: t.TempDir(), DataDir: t.TempDir(), Identities: &apptest.Identities{}, Storage: storagetest.NewMemory()}
	runArtifact := func(args ...string) string {
		t.Helper()
		out, _, err := run(t, a, "", append([]string{"artifact"}, args...)...)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	runArtifact("init", "s3://artifact-tests")
	path := filepath.Join(a.RepositoryDir, "example.bin")
	data := bytes.Repeat([]byte{0, 3, 128, 255}, 10000)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	runArtifact(artifactAddCommand, path)
	runArtifact(artifactPushCommand)
	var result struct {
		Data app.ArtifactQuery `json:"data"`
	}
	if err := json.Unmarshal([]byte(runArtifact("status")), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Data.Artifacts) != 1 || len(result.Data.Artifacts[0].Candidates) != 1 {
		t.Fatal(result)
	}
	row := &result.Data.Artifacts[0]
	commit := row.Candidates[0].Commit
	if got := runArtifact("export", row.ID, commit); !bytes.Equal([]byte(got), data) {
		t.Fatal("export changed bytes")
	}
	runArtifact("rm", row.ID, "--base", commit)
	result.Data = app.ArtifactQuery{}
	if err := json.Unmarshal([]byte(runArtifact("status")), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Data.Artifacts) != 1 || len(result.Data.Artifacts[0].Candidates) != 1 || result.Data.Artifacts[0].Candidates[0].Metadata != nil {
		t.Fatal("delete lost its tombstone")
	}
}

var errArtifactLostReply = errors.New("lost reply")

type artifactLostReply struct {
	storage.Store
	armed atomic.Bool
}

func (s *artifactLostReply) Publish(ctx context.Context, o storage.Object) error {
	if err := s.Store.Publish(ctx, o); err != nil {
		return err
	}
	if o.Kind == storage.ArtifactCommit && s.armed.Swap(false) {
		return errArtifactLostReply
	}
	return nil
}

func TestArtifactRetryUsesQueuedCommit(t *testing.T) {
	t.Parallel()
	remote := &artifactLostReply{Store: storagetest.NewMemory()}
	a := &app.App{RepositoryDir: t.TempDir(), DataDir: t.TempDir(), Identities: &apptest.Identities{}, Storage: remote}
	if _, _, err := run(t, a, "", "artifact", "init", "s3://artifact-tests"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(a.RepositoryDir, "file")
	if err := os.WriteFile(path, bytes.Repeat([]byte{0, 9}, 30000), 0o600); err != nil {
		t.Fatal(err)
	}
	remote.armed.Store(true)
	if _, _, err := run(t, a, "", "artifact", artifactAddCommand, path); err != nil {
		t.Fatal(err)
	}
	_, _, err := run(t, a, "", "artifact", artifactPushCommand)
	if !errors.Is(err, errArtifactLostReply) {
		t.Fatal(err)
	}
	token, _, _ := strings.Cut(strings.TrimPrefix(err.Error(), "outbox "), ", ")
	if len(token) != 32 {
		t.Fatalf("missing resumable token: %v", err)
	}
	if _, _, err := run(t, a, "", "artifact", "retry", token); err != nil {
		t.Fatal(err)
	}
	ids, err := remote.Discover(t.Context(), storage.ArtifactCommit, "")
	if err != nil || len(ids) != 1 {
		t.Fatal(ids, err)
	}
}
