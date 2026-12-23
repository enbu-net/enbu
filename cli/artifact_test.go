package cli

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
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
		out, _, err := run(t, a, "", args...)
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
	if _, _, err := run(t, a, "", "init", "s3://artifact-tests"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(a.RepositoryDir, "file")
	want := bytes.Repeat([]byte{0, 9}, 30000)
	if err := os.WriteFile(path, want, 0o600); err != nil {
		t.Fatal(err)
	}
	remote.armed.Store(true)
	added, _, err := run(t, a, "", artifactAddCommand, path)
	if err != nil {
		t.Fatal(err)
	}
	var tracked struct{ Data app.ArtifactFile }
	if err := json.Unmarshal([]byte(added), &tracked); err != nil {
		t.Fatal(err)
	}
	_, _, err = run(t, a, "", artifactPushCommand)
	if !errors.Is(err, errArtifactLostReply) {
		t.Fatal(err)
	}
	token, _, _ := strings.Cut(strings.TrimPrefix(err.Error(), "outbox "), ", ")
	if len(token) != 32 {
		t.Fatalf("missing resumable token: %v", err)
	}
	id := hex.EncodeToString(tracked.Data.ID[:])
	if out, _, err := run(t, a, "", "export", id, "--outbox", token); err != nil || !bytes.Equal([]byte(out), want) {
		t.Fatal("local export changed the queued bytes", err)
	}
	if _, _, err := run(t, a, "", "retry", token); err != nil {
		t.Fatal(err)
	}
	ids, err := remote.Discover(t.Context(), storage.ArtifactCommit)
	if err != nil || len(ids) != 1 {
		t.Fatal(ids, err)
	}
}

func TestArtifactNativeCommandsInSubfolder(t *testing.T) {
	t.Parallel()
	a := &app.App{RepositoryDir: t.TempDir(), DataDir: t.TempDir(), Identities: &apptest.Identities{}, Storage: storagetest.NewMemory()}
	if _, _, err := run(t, a, "", "init", "s3://nested"); err != nil {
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
	invoke("init", "s3://pull")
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
	if _, _, err := run(t, a, "", "init", "s3://control-retry"); err != nil {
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
	if err := os.WriteFile(path, []byte(req.Request), 0600); err != nil {
		t.Fatal(err)
	}
	text, _, err := run(t, a, "", "member", "inspect-request", path)
	if err != nil || !strings.Contains(text, req.Review.ComparisonCode) || !strings.Contains(text, req.Review.ExpiresAt) {
		t.Fatalf("inspect-request: %q, %v", text, err)
	}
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

func TestWorkspaceCommandsAreAlwaysAtRoot(t *testing.T) {
	t.Parallel()
	a := &app.App{RepositoryDir: t.TempDir(), DataDir: t.TempDir(), Identities: &apptest.Identities{}, Storage: storagetest.NewMemory()}
	check := func() {
		t.Helper()
		root := NewWithApp("test", a)
		for _, path := range []string{
			"init", "status", "add", "push", "pull", "rm", "resolve", "run",
			"checkout", "sync", "export", "retry", "recover",
			"control heads", "member request", "member approve", "history list", "history prepare-prune",
		} {
			cmd, _, err := root.Find(strings.Fields(path))
			if err != nil || cmd.CommandPath() != "enbu "+path || cmd.Hidden || !cmd.Runnable() {
				t.Fatalf("missing workspace command %q: %v", path, err)
			}
			if cmd.Flag("env") != nil || cmd.Flag("repository") != nil {
				t.Fatalf("%q accepts a retired workspace selector", path)
			}
		}
		// A command that requires arguments would fail if invoked with just
		// its name. Check registration directly, including hidden aliases.
		for _, path := range []string{
			"artifact", "join", "storage", "policy", "switch", "diff", "set", "unset",
			"member invite", "member requests", "member role", "history restore", "history compact",
		} {
			if _, rest, err := root.Find(strings.Fields(path)); err == nil && len(rest) == 0 {
				t.Fatalf("retired command %q is registered", path)
			}
		}
	}
	check()
	if _, _, err := run(t, a, "", "init", "s3://commands"); err != nil {
		t.Fatal(err)
	}
	check()
}

func TestSyncJSONPreservesSentCommitOnPullFailure(t *testing.T) {
	t.Parallel()
	a := &app.App{RepositoryDir: t.TempDir(), DataDir: t.TempDir(), Identities: &apptest.Identities{}, Storage: storagetest.NewMemory()}
	if _, _, err := run(t, a, "", "init", "s3://sync"); err != nil {
		t.Fatal(err)
	}
	const name = "to-send"
	if err := os.WriteFile(filepath.Join(a.RepositoryDir, name), []byte("send these bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := run(t, a, "", "add", name); err != nil {
		t.Fatal(err)
	}
	// The push succeeds before the missing output fails the pull.
	response, err := executeJSONResult(t, New("test", a, Process{Dir: a.RepositoryDir}), "sync", "missing", "--json")
	if err == nil || response["ok"] != false || stringField(t, objectField(t, response, "error"), "code") == "" {
		t.Fatal("missing failure response", response, err)
	}
	sent := objectField(t, objectField(t, response, "data"), "sent")
	loc, err := a.ArtifactLocation()
	if err != nil {
		t.Fatal(err)
	}
	query, err := a.ArtifactQuery(t.Context(), loc)
	if err != nil || len(query.Artifacts) != 1 || len(query.Artifacts[0].Candidates) != 1 {
		t.Fatal("missing published change", err)
	}
	if commit := stringField(t, sent, "commit"); commit == "" || commit != query.Artifacts[0].Candidates[0].Commit {
		t.Fatal("missing or wrong sent commit", sent)
	}
	success := executeJSON(t, New("test", a, Process{Dir: a.RepositoryDir}), "sync", name, "--json")
	if success["ok"] != true {
		t.Fatal(success)
	}
}

type truncatedExport struct{ *os.File }

func (s truncatedExport) Seek(offset int64, whence int) (int64, error) {
	n, err := s.File.Seek(0, io.SeekEnd)
	if err != nil {
		return 0, err
	}
	if err := s.Truncate(n - 1); err != nil {
		return 0, err
	}
	return s.File.Seek(offset, whence)
}

func TestExportWithholdsPlaintextUntilVerified(t *testing.T) {
	t.Parallel()
	// Enough data to span multiple age chunks, so truncation loses the
	// last authentication tag after the first chunks have been verified.
	secret := []byte("private-multi-chunk-export-canary")
	payload := bytes.Repeat(secret, 50000)
	for _, mode := range []string{"success", "late-error", "truncated"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			file, err := os.CreateTemp(t.TempDir(), "export-*")
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			var spool io.ReadWriteSeeker = file
			if mode == "truncated" {
				spool = truncatedExport{file}
			}
			var stdout bytes.Buffer
			err = verifiedExport(spool, &stdout, func(w io.Writer) error {
				if _, err := w.Write(payload); err != nil {
					return err
				}
				if mode == "late-error" {
					return errArtifactLostReply
				}
				return nil
			})
			if mode == "success" {
				if err != nil || !bytes.Equal(stdout.Bytes(), payload) {
					t.Fatal("round trip failed", err)
				}
			} else if err == nil || stdout.Len() != 0 {
				t.Fatal("a failed export released plaintext", err)
			}
			if mode == "late-error" && !errors.Is(err, errArtifactLostReply) {
				t.Fatal("lost the original export failure", err)
			}
			raw, err := os.ReadFile(file.Name())
			if err != nil || len(raw) == 0 || bytes.Contains(raw, secret) {
				t.Fatal("expected only ciphertext in the spool", err)
			}
		})
	}
}

func TestHistoryPruneWithoutGitHub(t *testing.T) {
	t.Parallel()
	a, _, _ := artifactRunProject(t, artifactRunInput(1, ".env", "COLOR=blue\n"))
	out, stderr, err := run(t, a, "", "history", "prepare-prune")
	if err != nil || stderr != "" {
		t.Fatalf("prepare-prune: %v, stderr = %q", err, stderr)
	}
	var plan struct {
		Data struct{ Control string }
	}
	if err := json.Unmarshal([]byte(out), &plan); err != nil || plan.Data.Control == "" {
		t.Fatalf("reading control: %v", err)
	}
	_, stderr, err = run(t, a, "", "history", "prune", plan.Data.Control)
	if err != nil || stderr != "" || a.Runtime.GHCRDeleteToken != nil {
		t.Fatalf("prune: %v, stderr = %q", err, stderr)
	}
}
