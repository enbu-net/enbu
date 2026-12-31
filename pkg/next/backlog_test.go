//go:build scale

package next

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"strings"
	"sync"
	"testing"

	wire "github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

type backlog struct {
	*pageStore
	lists int
}

func (b *backlog) List(ctx context.Context, p string) ([]string, error) {
	b.lists++
	var results []string
	for k := range b.pages {
		if strings.HasPrefix(k, p) {
			if len(results) == 1<<17 {
				return nil, ErrLimit
			}
			results = append(results, k)
		}
	}
	return results, ctx.Err()
}

// Isolate the signed inbox and checkpoint paths. Each writer owns a
// disjoint range of names and advances the parent for every replacement.
func buildBacklog(t *testing.T, b *backlog, v *view, n int) {
	t.Helper()
	const workers = 4
	var writers [1000]*Client
	for i := range writers {
		writers[i] = makeWriter(t, v)
	}
	var group sync.WaitGroup
	var mu sync.Mutex
	for worker := range workers {
		group.Go(func() {
			heads := map[wire.ArtifactID]wire.VersionID{}
			for i := worker; i < n; i += workers {
				c := writers[i%len(writers)]
				name := fmt.Sprintf("data-%d", i%125000)
				id := fileID(v.scope, name)
				x := material(name)
				x.Material.Inline = fmt.Appendf(nil, "row %d", i)
				edit := wire.Edit{Artifact: id, Value: x, Observed: []wire.VersionID{}}
				if k, ok := heads[id]; ok {
					edit.Observed = append(edit.Observed, k)
				}
				q := &queued{}
				ch := &wire.ChangesPayload{ObservedAnchor: anchor(v.anchor), Edits: []wire.Edit{edit}}
				if err := c.sealChange(v, q, ch); err != nil {
					t.Error(err)
					return
				}
				heads[id] = wire.VersionID{Artifact: id, Commit: wire.StatementID(q.ID)}
				mu.Lock()
				b.pages[entryKey(v.anchor, q.Route, q.ID)] = q.Raw
				mu.Unlock()
			}
		})
	}
	group.Wait()
	if t.Failed() {
		t.FailNow()
	}
}

func TestSignedBacklog(t *testing.T) {
	t.Parallel()
	const events = 460613
	b := &backlog{pageStore: &pageStore{pages: map[string][]byte{}}}
	v := emptyView(Scope{1})
	v.key = make([]byte, 32)
	rand.Read(v.key)
	v.anchor = ID{55}
	v.snap.Label = "archive"
	defer v.close()
	buildBacklog(t, b, v, events)
	t.Logf("sealed %d changes, %d writers", len(b.pages), len(v.members))
	c := &Client{remote: b, state: journal{Genesis: ID{13}}}
	if err := c.readInbox(t.Context(), v); err != nil {
		t.Fatal(err)
	}
	if v.invalid+v.pending != 0 || len(v.applied) != events || len(v.live) != 125000 {
		t.Fatal("bad replay", v.invalid, v.pending, len(v.applied), len(v.live))
	}
	t.Logf("verified %d events, %d survivors, %d prefix lists, %d bytes fetched", len(v.applied), len(v.live), b.lists, b.transferred)
	if err := c.cover(t.Context(), v); err != nil {
		t.Fatal(err)
	}
	wanted := map[ID]bool{{22}: false}
	for _, i := range []int{0, 16383, 16384, events - 1} {
		wanted[ID(v.applied[i])] = false
	}
	if err := c.matchProofs(t.Context(), v, wanted); err != nil {
		t.Fatal(err)
	}
	for id, seen := range wanted {
		if seen == (id == ID{22}) {
			t.Fatal("wrong proof")
		}
	}
	if err := c.writePages(t.Context(), v); err != nil {
		t.Fatal(err)
	}
	h := &control{}
	if err := c.plan(t.Context(), h, v.scope, v.retire()); err != nil {
		t.Fatal(err)
	}
	t.Logf("index partitions=%d receipts=%d retirement pages=%d", len(v.snap.Pages), len(v.snap.Receipts[0].Pages), len(h.Plans))
}

// Drive real-width prefixes past the provider's listing limit. All IDs
// occupy the same route and even share their first four digest digits.
func TestSkewedListAtStoreLimit(t *testing.T) {
	t.Parallel()
	const count = (1 << 17) + 1
	b := &backlog{pageStore: &pageStore{pages: make(map[string][]byte, count)}}
	c := &Client{remote: b}
	a := ID{7}
	for i := range uint32(count) {
		var id ID
		binary.LittleEndian.PutUint32(id[2:6], i)
		b.pages[entryKey(a, "abc", id)] = nil
	}
	keys, err := c.collect(t.Context(), inbox(a)+"a")
	if err != nil || len(keys) != count {
		t.Fatal("incomplete skewed partition", len(keys), err)
	}
	for _, key := range keys {
		if _, ok := b.pages[key]; !ok {
			t.Fatal("unexpected or duplicate key")
		}
		delete(b.pages, key)
	}
	t.Logf("one route, %d unique keys, %d listing calls, %d missing", len(keys), b.lists, len(b.pages))
}
