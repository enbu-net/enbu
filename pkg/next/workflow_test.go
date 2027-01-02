package next_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/next"
	"github.com/enbu-net/enbu/pkg/next/store"
)

func TestArchiveRetainsAccess(t *testing.T) {
	t.Parallel()
	f := setup(t)
	d := f.newDevice()
	f.join(d, f.s, next.Writer)
	data := []byte{0, 255, 1}
	_, err := d.Share(f.ctx, f.s, []next.Edit{{Name: "data", Data: data}})
	ok(t, err)
	st, err := f.admin.Sync(f.ctx, f.s)
	ok(t, err)
	want(t, d.ConfigureEnvironment(f.ctx, f.s, st.Anchor, "hidden", true), next.ErrDenied)
	ok(t, f.admin.ConfigureEnvironment(f.ctx, f.s, st.Anchor, "finished", true))
	want(t, f.admin.ConfigureEnvironment(f.ctx, f.s, st.Anchor, "stale", false), next.ErrConflict)
	f.restart(d)
	st, err = d.Describe(f.ctx, f.s)
	ok(t, err)
	if !st.Archived || st.Label != "finished" {
		t.Fatal(st)
	}
	got, err := d.Read(f.ctx, f.s, "data", next.ID{})
	ok(t, err)
	if !bytes.Equal(got, data) {
		t.Fatal(got)
	}
	_, err = d.Share(f.ctx, f.s, []next.Edit{{Name: "new"}})
	want(t, err, next.ErrDenied)
	_, err = f.admin.Upload(f.ctx, f.s, next.Edit{Name: "new"}, bytes.NewReader(data))
	want(t, err, next.ErrDenied)
	ok(t, f.admin.ConfigureEnvironment(f.ctx, f.s, st.Anchor, "active", false))
	_, err = d.Share(f.ctx, f.s, []next.Edit{{Name: "new"}})
	ok(t, err)
}

func TestAtomicMove(t *testing.T) {
	t.Parallel()
	f := setup(t)
	const old = "docs/old.bin"
	const dst = "other/new.bin"
	data := bytes.Repeat([]byte{0, 255, 3}, 44000)
	_, err := f.admin.Upload(f.ctx, f.s, next.Edit{Name: old}, bytes.NewReader(data))
	ok(t, err)
	st, err := f.admin.Sync(f.ctx, f.s)
	ok(t, err)
	edit := next.Edit{Name: old, Expected: st.Files[0].Token, Anchor: st.Anchor}
	for _, bad := range []string{"../out", "/etc/passwd", "a//b", "a/./b", "x/../sub", "x\\z", "C:/test", "name:ads", old} {
		_, err = f.admin.Rename(f.ctx, f.s, edit, bad)
		want(t, err, next.ErrInvalid)
	}
	_, err = f.admin.Share(f.ctx, f.s, []next.Edit{{Name: "other"}})
	ok(t, err)
	_, err = f.admin.Rename(f.ctx, f.s, edit, "other")
	want(t, err, next.ErrConflict)
	id, err := f.admin.Rename(f.ctx, f.s, edit, dst)
	ok(t, err)
	ok(t, f.admin.Cut(f.ctx, f.s))
	f.restart(f.admin)
	got, err := f.admin.Read(f.ctx, f.s, dst, id)
	ok(t, err)
	if !bytes.Equal(got, data) {
		t.Fatal("moved bytes changed")
	}
	_, err = f.admin.Read(f.ctx, f.s, old, next.ID{})
	want(t, err, next.ErrMissing)
	_, err = f.admin.Rename(f.ctx, f.s, edit, "attempt")
	want(t, err, next.ErrLate)
}

type interruptGet struct {
	*store.Memory
	count int
	stop  int
}

func (r *interruptGet) Get(ctx context.Context, key string) ([]byte, error) {
	if strings.HasPrefix(key, "b-") {
		r.count++
		if r.stop == r.count {
			return nil, io.ErrUnexpectedEOF
		}
	}
	return r.Memory.Get(ctx, key)
}

func TestResumeAuthenticatedDownload(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	disk, err := store.OpenDisk(dir)
	ok(t, err)
	defer func() { _ = disk.Close() }()
	remote := &interruptGet{Memory: store.NewMemory()}
	k := keys(t)
	ctx := t.Context()
	c, err := next.Init(ctx, remote, disk, k)
	ok(t, err)
	s := c.Info().Scopes[0]
	data := bytes.Repeat([]byte("test data"), next.ChunkSize/9+10)
	id, err := c.Upload(ctx, s, next.Edit{Name: "item"}, bytes.NewReader(data))
	ok(t, err)
	var result bytes.Buffer
	save := func(write func(io.Writer) error) error { result.Reset(); return write(&result) }
	remote.count, remote.stop = 0, 2
	_, err = c.Export(ctx, s, "item", id, "test", save)
	want(t, err, io.ErrUnexpectedEOF)
	if result.Len() != next.ChunkSize {
		t.Fatal(result.Len())
	}
	entries, err := os.ReadDir(filepath.Join(dir, "download"))
	ok(t, err)
	if len(entries) != 2 {
		t.Fatal(entries)
	}
	for _, entry := range entries {
		raw, err := os.ReadFile(filepath.Join(dir, "download", entry.Name()))
		ok(t, err)
		if bytes.Contains(raw, data[:80]) {
			t.Fatal("plaintext in partial cache")
		}
	}
	ok(t, disk.Close())
	disk, err = store.OpenDisk(dir)
	ok(t, err)
	c, err = next.Open(ctx, remote, disk, k, next.ID{})
	ok(t, err)
	remote.count = 0
	_, err = c.Export(ctx, s, "item", id, "test", save)
	ok(t, err)
	if remote.count != 1 || !bytes.Equal(result.Bytes(), data) {
		t.Fatal("failed to reuse cache", remote.count)
	}
	if _, err = os.Stat(filepath.Join(dir, "download")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
}

func TestOfflineCancellationAfterHandover(t *testing.T) {
	t.Parallel()
	f := setup(t)
	writer, _, p := pausedWriter(t, f)
	offline, cancel := context.WithCancel(f.ctx)
	cancel()
	want(t, writer.Cancel(offline, p), context.Canceled)
	checkObjects(t, f, ticketPrefix, 0)
	g := reviewGuardian(t, f)
	ok(t, g.TakeOver(f.ctx, f.admin.Device()))
	f.restart(writer)
	_, err := writer.Maintain(f.ctx)
	ok(t, err)
	checkObjects(t, f, ticketPrefix, 1)
	_, err = g.Maintain(f.ctx)
	ok(t, err)
	checkObjects(t, f, ticketPrefix, 0)
	checkObjects(t, f, "b-", 0)
}

type stageImage struct {
	*store.Memory
	local, copyLocal, copyStore *store.Memory
}

func captureObjects(ctx context.Context, src *store.Memory) (*store.Memory, error) {
	dst := store.NewMemory()
	names, err := src.List(ctx, "")
	if err != nil {
		return nil, err
	}
	for _, name := range names {
		raw, err := src.Read(name)
		if err != nil {
			return nil, err
		}
		if err := dst.Write(name, raw); err != nil {
			return nil, err
		}
	}
	return dst, nil
}

func (r *stageImage) Create(ctx context.Context, key string, raw []byte) error {
	if err := r.Memory.Create(ctx, key, raw); err != nil {
		return err
	}
	if !strings.HasPrefix(key, "s-") || r.copyLocal != nil {
		return nil
	}
	// Snapshot both devices after a successful remote write, before its reply.
	var err error
	r.copyLocal, err = captureObjects(ctx, r.local)
	if err == nil {
		r.copyStore, err = captureObjects(ctx, r.Memory)
	}
	return err
}

func TestAuthorityPowerLoss(t *testing.T) {
	t.Parallel()
	f := setup(t)
	g := reviewGuardian(t, f)
	f.prune(512)
	n, b := f.repo.Size()
	r := &stageImage{Memory: f.repo, local: f.admin.local}
	f.reconnect(f.admin, r)
	ok(t, f.admin.DisableRecovery(f.ctx, g.Device()))
	if r.copyLocal == nil || r.copyStore == nil {
		t.Fatal("fault point never reached")
	}
	client, err := next.Open(f.ctx, r.copyStore, r.copyLocal, f.admin.keys, next.ID{})
	ok(t, err)
	_, err = client.Maintain(f.ctx)
	ok(t, err)
	if count, size := r.copyStore.Size(); count != n || size != b {
		t.Fatalf("orphaned metadata %d / %d bytes", count-n, size-b)
	}
	st, err := client.Sync(f.ctx, f.s)
	ok(t, err)
	if st.Members[g.Device()] != next.Recovery {
		t.Fatal("applied interrupted change")
	}
	// A normally published control must never be collected by the same journal.
	f.restart(f.admin)
	_, err = f.admin.Maintain(f.ctx)
	ok(t, err)
	if f.status(f.admin).Members[g.Device()] != "" {
		t.Fatal("revocation lost")
	}
}

func TestBatchKeepsReviewedAudience(t *testing.T) {
	t.Parallel()
	f := setup(t)
	start := f.status(f.admin).Anchor
	_, err := f.admin.Share(f.ctx, f.s, write("in batch", ""))
	ok(t, err)
	resume, err := f.admin.CheckpointBatch(f.ctx, f.s, start)
	ok(t, err)
	if resume == start || len(f.admin.Pending()) != 0 {
		t.Fatal("did not settle preceding files")
	}
	f.join(f.newDevice(), f.s, next.Reader)
	_, err = f.admin.CheckpointBatch(f.ctx, f.s, resume)
	want(t, err, next.ErrConflict)
	_, err = f.admin.Upload(f.ctx, f.s, next.Edit{Name: "next", Anchor: resume}, strings.NewReader("next"))
	want(t, err, next.ErrLate)
}
