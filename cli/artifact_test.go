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
	"github.com/enbu-net/enbu/pkg/artifact"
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

func TestArtifactNativeCommandsInSubfolder(t *testing.T) {
	t.Parallel()
	a := &app.App{RepositoryDir: t.TempDir(), DataDir: t.TempDir(), Identities: &apptest.Identities{}, Storage: storagetest.NewMemory()}
	if _, _, err := run(t, a, "", "artifact", "init", "s3://nested"); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(a.RepositoryDir, "config")
	if err := os.Mkdir(sub, 0750); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(sub, "edited.txt")
	if err := os.WriteFile(file, []byte("local"), 0600); err != nil {
		t.Fatal(err)
	}
	invoke := func(args ...string) {
		t.Helper()
		cmd := New("test", a, Process{Dir: sub})
		cmd.SetOut(new(bytes.Buffer))
		cmd.SetArgs(args)
		if err := cmd.ExecuteContext(t.Context()); err != nil {
			t.Fatal(args, err)
		}
	}
	invoke("add", "edited.txt")
	invoke("rm", "edited.txt")
	invoke("add", "edited.txt")
	invoke("push")
	invoke("rm", "edited.txt")
	invoke("push")
	loc, err := a.ArtifactLocation()
	if err != nil {
		t.Fatal(err)
	}
	view, err := a.ArtifactQuery(t.Context(), loc)
	if err != nil || len(view.Files) != 0 || len(view.Artifacts) != 1 || len(view.Artifacts[0].Candidates) != 1 || view.Artifacts[0].Candidates[0].Metadata != nil {
		t.Fatal(view, err)
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != "local" {
		t.Fatal("rm changed local copy", err)
	}
}

func TestArtifactPullNewPathsNeedConsent(t *testing.T) {
	t.Parallel()
	a := &app.App{RepositoryDir: t.TempDir(), DataDir: t.TempDir(), Identities: &apptest.Identities{}, Storage: storagetest.NewMemory()}
	invoke := func(args ...string) {
		t.Helper()
		if _, _, err := run(t, a, "", args...); err != nil {
			t.Fatal(args, err)
		}
	}
	invoke("artifact", "init", "s3://pull")
	loc, err := a.ArtifactLocation()
	if err != nil {
		t.Fatal(err)
	}
	const name = "new.txt"
	file := filepath.Join(a.RepositoryDir, name)
	_, err = a.ArtifactApply(t.Context(), loc, []app.ArtifactInput{{
		ID: artifact.ID{1}, Metadata: artifact.Metadata{Name: name, Mode: artifact.Opaque, Tags: []string{}, Annotations: map[string]string{}}, Source: strings.NewReader("download"),
	}})
	if err != nil {
		t.Fatal(err)
	}
	invoke("pull")
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("unapproved path written", err)
	}
	invoke("pull", "--yes")
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	invoke("pull")
	if data, err := os.ReadFile(file); err != nil || string(data) != "download" {
		t.Fatal(string(data), err)
	}
}

func TestArtifactMemberApprovalAndRetry(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store := storagetest.NewMemory()
	a := &app.App{RepositoryDir: t.TempDir(), DataDir: t.TempDir(), Identities: &apptest.Identities{}, Storage: store}
	if _, _, err := run(t, a, "", "artifact", "init", "s3://control-retry"); err != nil {
		t.Fatal(err)
	}
	loc, err := a.ArtifactLocation()
	if err != nil {
		t.Fatal(err)
	}
	peer := &app.App{DataDir: t.TempDir(), Identities: &apptest.Identities{}, Storage: store}
	req, err := peer.ArtifactRequestDocument(ctx, loc)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "request.json")
	approve := func(request string) error {
		t.Helper()
		if err := os.WriteFile(path, []byte(request), 0600); err != nil {
			t.Fatal(err)
		}
		_, _, err := run(t, a, "", "member", "approve", path, req.Device)
		return err
	}
	for _, invalid := range []string{req.Request + "{}", req.Request + strings.Repeat(" ", 65536), strings.Replace(req.Request, req.Device, loc.Genesis, 1)} {
		if err := approve(invalid); err == nil {
			t.Fatal("accepted ambiguous request or device")
		}
	}
	a.Storage = storagetest.Wrap(store, storagetest.Hooks{Publish: func(context.Context, storage.Store, storage.Object) error {
		return errArtifactLostReply
	}})
	if err := approve(req.Request); !errors.Is(err, errArtifactLostReply) {
		t.Fatal(err)
	}
	a.Storage = store
	view, err := a.ArtifactQuery(ctx, loc)
	if err != nil || view.Management == "" {
		t.Fatal("missing staged membership", err)
	}
	if _, _, err := run(t, a, "", "control", "retry", view.Management); err != nil {
		t.Fatal(err)
	}
	if _, err := peer.ArtifactQuery(ctx, loc); err != nil {
		t.Fatal(err)
	}
}
