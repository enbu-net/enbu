package cli

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/app/apptest"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
	"github.com/opencontainers/go-digest"
)

func invokeHistoryTest(t *testing.T, a *app.App, args ...string) string {
	t.Helper()
	out, _, err := run(t, a, "", args...)
	if err != nil {
		t.Fatal(args, err)
	}
	return out
}

func readHistoryTest(t *testing.T, a *app.App, id string) app.ArtifactHistoryList {
	t.Helper()
	var result struct {
		Data app.ArtifactHistoryList `json:"data"`
	}
	if err := json.Unmarshal([]byte(invokeHistoryTest(t, a, "history", "list", id, "--json")), &result); err != nil {
		t.Fatal(err)
	}
	if result.Data.ID != id {
		t.Fatal(result)
	}
	return result.Data
}

func checkHistoryRow(t *testing.T, rows []app.ArtifactHistoryVersion, want app.ArtifactHistoryVersion) {
	t.Helper()
	i := slices.Index(rows, want)
	if i < 0 {
		t.Fatalf("missing %+v in %+v", want, rows)
	}
}

func TestArtifactHistoryListsEditsWithoutFetchingBlobs(t *testing.T) {
	t.Parallel()
	a := newHistoryTestApp(t, storagetest.NewMemory())
	invokeHistoryTest(t, a, "init", "s3://history-list")
	file := filepath.Join(a.RepositoryDir, ".env")
	original := strings.Repeat("EXAMPLE=value\n", 3000)
	if err := os.WriteFile(file, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	invokeHistoryTest(t, a, artifactAddCommand, file)
	invokeHistoryTest(t, a, artifactPushCommand)
	status := historyStatus(t, a)
	id, first := status.Artifacts[0].ID, status.Artifacts[0].Candidates[0].Commit
	const updated = "EXAMPLE=updated\n"
	if err := os.WriteFile(file, []byte(updated), 0600); err != nil {
		t.Fatal(err)
	}
	invokeHistoryTest(t, a, artifactPushCommand, id, file, "--base", first)
	status = historyStatus(t, a)
	second := status.Artifacts[0].Candidates[0].Commit
	if old := invokeHistoryTest(t, a, "export", id, first, "--history"); old != original {
		t.Fatal("historical export did not read the original version")
	}
	if current := invokeHistoryTest(t, a, "export", id, second); current != updated {
		t.Fatal("current export did not read the edited version")
	}
	store := a.Storage
	a.Storage = metadataOnlyStore(store)
	rows := readHistoryTest(t, a, id).Versions
	if len(rows) != 2 || rows[0].Commit != second || rows[1].Commit != first {
		t.Fatal(rows)
	}
	checkHistoryRow(t, rows, app.ArtifactHistoryVersion{Commit: first, Name: ".env", Export: "history"})
	checkHistoryRow(t, rows, app.ArtifactHistoryVersion{Commit: second, Name: ".env", Export: "current", Current: true})
	a.Storage = store
	invokeHistoryTest(t, a, artifactRemoveCommand, id, "--base", second)
	status = historyStatus(t, a)
	last := status.Artifacts[0].Candidates[0].Commit
	rows = readHistoryTest(t, a, id).Versions
	if len(rows) != 3 || rows[0].Commit != last || rows[1].Commit != second || rows[2].Commit != first {
		t.Fatal(rows)
	}
	checkHistoryRow(t, rows, app.ArtifactHistoryVersion{Commit: last, Current: true, Deleted: true})
}

func newHistoryTestApp(t *testing.T, store storage.Store) *app.App {
	t.Helper()
	return &app.App{RepositoryDir: t.TempDir(), DataDir: t.TempDir(), Identities: &apptest.Identities{}, Storage: store}
}

func historyStatus(t *testing.T, a *app.App) app.ArtifactQuery {
	t.Helper()
	loc, err := a.ArtifactLocation()
	if err != nil {
		t.Fatal(err)
	}
	status, err := a.ArtifactQuery(t.Context(), loc)
	if err != nil {
		t.Fatal(err)
	}
	return status
}

func metadataOnlyStore(store storage.Store) storage.Store {
	err := errors.New("history must read metadata only")
	return storagetest.Wrap(store, storagetest.Hooks{
		FetchHead: func(ctx context.Context, next storage.Store, kind storage.Kind, rev digest.Digest) ([]byte, error) {
			if kind == storage.ArtifactManifest || kind == storage.ArtifactChunk {
				return nil, err
			}
			return next.FetchHead(ctx, kind, rev)
		},
		Publish: func(context.Context, storage.Store, storage.Object) error { return err },
		Delete:  func(context.Context, storage.Store, storage.Kind, digest.Digest) error { return err },
	})
}

func TestArtifactHistoryRespectsEpochGrantsAndPruning(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store := storagetest.NewMemory()
	owner, peer := newHistoryTestApp(t, store), newHistoryTestApp(t, store)
	invokeHistoryTest(t, owner, "init", "s3://history-grants")
	loc, err := owner.ArtifactLocation()
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(owner.RepositoryDir, ".env")
	if err := os.WriteFile(file, []byte("EXAMPLE=before\n"), 0600); err != nil {
		t.Fatal(err)
	}
	invokeHistoryTest(t, owner, artifactAddCommand, file)
	invokeHistoryTest(t, owner, artifactPushCommand)
	view := historyStatus(t, owner)
	id, old := view.Artifacts[0].ID, view.Artifacts[0].Candidates[0].Commit
	if err := os.WriteFile(file, []byte("EXAMPLE=after\n"), 0600); err != nil {
		t.Fatal(err)
	}
	invokeHistoryTest(t, owner, artifactPushCommand, id, file, "--base", old)
	current := historyStatus(t, owner).Artifacts[0].Candidates[0].Commit
	cachedOwner := warmHistoryPreview(t, owner)
	peerDevice := historyTestAdmit(t, owner, peer, loc)
	peer.Storage = metadataOnlyStore(store)
	rows := readHistoryTest(t, peer, id).Versions
	if len(rows) != 1 {
		t.Fatal("only the authorized current baseline should be visible", rows)
	}
	checkHistoryRow(t, rows, app.ArtifactHistoryVersion{Commit: current, Name: ".env", Export: "current", Current: true})
	invokeHistoryTest(t, owner, "member", "grant-history", peerDevice, view.Keys)
	rows = readHistoryTest(t, peer, id).Versions
	if len(rows) != 2 {
		t.Fatal("grant did not expose retained history", rows)
	}
	checkHistoryRow(t, rows, app.ArtifactHistoryVersion{Commit: old, Name: ".env", Export: "history"})
	control, err := owner.ArtifactPreparePrune(ctx, loc)
	if err != nil {
		t.Fatal(err)
	}
	invokeHistoryTest(t, owner, "history", "prune", hex.EncodeToString(control[:]))
	for _, device := range []*app.App{peer, cachedOwner} {
		rows = readHistoryTest(t, device, id).Versions
		if len(rows) != 1 {
			t.Fatal("pruned version appeared as available", rows)
		}
		checkHistoryRow(t, rows, app.ArtifactHistoryVersion{Commit: current, Name: ".env", Export: "current", Current: true})
	}
	// A superseded checkpoint copy is not an exportable archived edit.
	if err := os.WriteFile(file, []byte("EXAMPLE=latest\n"), 0600); err != nil {
		t.Fatal(err)
	}
	invokeHistoryTest(t, owner, artifactPushCommand, id, file, "--base", current)
	latest := historyStatus(t, owner).Artifacts[0].Candidates[0].Commit
	rows = readHistoryTest(t, peer, id).Versions
	if len(rows) != 1 {
		t.Fatal("superseded checkpoint copy appeared as available", rows)
	}
	checkHistoryRow(t, rows, app.ArtifactHistoryVersion{Commit: latest, Name: ".env", Export: "current", Current: true})
}

func historyTestAdmit(t *testing.T, owner, peer *app.App, loc app.ArtifactLocation) string {
	t.Helper()
	desc, err := os.ReadFile(filepath.Join(owner.RepositoryDir, app.ArtifactDescriptor))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(peer.RepositoryDir, app.ArtifactDescriptor), desc, 0600); err != nil {
		t.Fatal(err)
	}
	req, err := peer.ArtifactRequestDocument(t.Context(), loc)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := owner.AdmitArtifactRequest(t.Context(), loc, req.Request, req.Device); err != nil {
		t.Fatal(err)
	}
	return req.Device
}

// Use the same legitimate identity with a separate, cold local data
// directory, so the first preview cannot satisfy itself from a pinned replica.
func warmHistoryPreview(t *testing.T, owner *app.App) *app.App {
	t.Helper()
	cached := newHistoryTestApp(t, owner.Storage)
	cached.Identities = owner.Identities
	cached.RepositoryDir = owner.RepositoryDir
	historyStatus(t, cached)
	cached.Storage = storagetest.Wrap(owner.Storage, storagetest.Hooks{
		FetchHead: func(ctx context.Context, next storage.Store, kind storage.Kind, rev digest.Digest) ([]byte, error) {
			if kind == storage.ArtifactCommit || kind == storage.ArtifactChanges {
				return nil, errors.New("preview must use warmed metadata")
			}
			return next.FetchHead(ctx, kind, rev)
		},
	})
	historyStatus(t, cached) // Older Commit headers and Changes must both be cached.
	cached.Storage = owner.Storage
	return cached
}

func TestArtifactHistoryListRejectsMalformedIDAsInvalidArgument(t *testing.T) {
	t.Parallel()
	a := newHistoryTestApp(t, storagetest.NewMemory())
	invokeHistoryTest(t, a, "init", "s3://history-malformed")
	for _, id := range []string{"zz", strings.Repeat("A", 32), strings.Repeat("1", 31)} {
		_, _, err := run(t, a, "", "history", "list", id)
		if !apperr.Is(err, apperr.CodeInvalidArgument) {
			t.Fatalf("%q: want invalid_argument, got %v (code %q)", id, err, apperr.CodeOf(err))
		}
	}
}
