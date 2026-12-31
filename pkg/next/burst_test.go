//go:build scale

package next_test

import (
	"fmt"
	"sync"
	"testing"

	"github.com/enbu-net/enbu/pkg/next"
	"github.com/enbu-net/enbu/pkg/next/store"
)

// All clients start with an empty file list. Prepare in a bounded pool,
// then release 1000 independently signed writers behind the same barrier.
// Reopening drops the in-process roster, as if each were a separate device.
func TestThousandWriters(t *testing.T) {
	t.Parallel()
	f := setup(t)
	const writers = 1000
	devices := make([]*device, writers)
	devices[0] = f.admin
	batch := make([]next.Admission, writers-1)
	for i := range batch {
		d := f.newDevice()
		raw, err := d.Request(f.ctx, f.s)
		ok(t, err)
		batch[i] = next.Admission{Device: d.Device(), Role: next.Writer, Request: raw}
		devices[i+1] = d
	}
	ok(t, f.admin.AdmitMany(f.ctx, f.s, batch))
	ids := prepareWriters(t, f, devices)
	ready := make(chan struct{})
	results := make(chan error, writers)
	for i, d := range devices {
		go func() { <-ready; results <- d.Send(f.ctx, ids[i]) }()
	}
	close(ready)
	for range writers {
		ok(t, <-results)
	}
	st := f.status(f.admin)
	if st.Applied != writers || st.Waiting+st.Invalid != 0 || len(st.Files) != 1 || len(st.Files[0].Versions) != writers {
		t.Fatalf("lost edits: %d applied, %d files", st.Applied, len(st.Files))
	}
	_, peak := f.repo.Size()
	edit := write("reviewed", st.Files[0].Token)
	edit[0].Resolve = true
	_, err := f.admin.Share(f.ctx, f.s, edit)
	ok(t, err)
	ok(t, f.admin.Cut(f.ctx, f.s))
	f.prune(128)
	if string(f.read(devices[writers-1], secretFile)) != "reviewed" {
		t.Fatal("wrong resolved value")
	}
	n, after := f.repo.Size()
	t.Logf("1000 simultaneous sends, %d concurrent versions, %d bytes before resolution, %d bytes (%d objects) after cut/prune", len(st.Files[0].Versions), peak, after, n)
}

func prepareWriters(t *testing.T, f *team, devices []*device) []next.ID {
	t.Helper()
	ids := make([]next.ID, len(devices))
	var group sync.WaitGroup
	sem := make(chan struct{}, 4)
	for i, d := range devices {
		sem <- struct{}{}
		group.Go(func() {
			defer func() { <-sem }()
			id, err := d.Stage(f.ctx, f.s, write(fmt.Sprintf("writer %d", i), ""))
			if err != nil {
				t.Errorf("stage %d: %v", i, err)
				return
			}
			ids[i] = id
			journal, err := d.local.Read("journal")
			if err != nil {
				t.Error(err)
				return
			}
			local := store.NewMemory()
			if err := local.Write("journal", journal); err != nil {
				t.Error(err)
				return
			}
			reopened, err := next.Open(f.ctx, f.repo, local, d.keys, next.ID{})
			if err != nil {
				t.Error(err)
				return
			}
			d.Client, d.local = reopened, local
		})
	}
	group.Wait()
	if t.Failed() {
		t.FailNow()
	}
	return ids
}
