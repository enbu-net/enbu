package storage

import (
	"bytes"
	"context"
	"crypto/sha512"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/opencontainers/go-digest"
)

// countingLocal counts the heads fetched from a local store, by kind.
type countingLocal struct {
	Store
	mu    sync.Mutex
	heads map[Kind]int
}

func newCountingLocal(t *testing.T) *countingLocal {
	t.Helper()
	return &countingLocal{Store: NewLocal(t.TempDir()), heads: map[Kind]int{}}
}

func (c *countingLocal) FetchHead(ctx context.Context, kind Kind, scope string, rev digest.Digest) ([]byte, error) {
	c.mu.Lock()
	c.heads[kind]++
	c.mu.Unlock()
	return c.Store.FetchHead(ctx, kind, scope, rev)
}

func publishControls(t *testing.T, s Store, from, n int) []digest.Digest {
	t.Helper()
	var out []digest.Digest
	for i := from; i < from+n; i++ {
		o := testObject(KindControl, "", fmt.Sprintf("control %d", i), "")
		o.Payload = nil
		if err := s.Publish(context.Background(), o); err != nil {
			t.Fatal(err)
		}
		out = append(out, o.Rev)
	}
	return out
}

// readAll lists the Controls through a new head cache in dir, fetches every
// head, and returns the cache.
func readAll(t *testing.T, s Store, dir string) *headCache {
	t.Helper()
	ctx := context.Background()
	c := WithHeadCache(s, dir, NewHeadMemory()).(*headCache)
	revs, err := c.Discover(ctx, KindControl, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, rev := range revs {
		head, err := c.FetchHead(ctx, KindControl, "", rev)
		if err != nil || digest.SHA384.FromBytes(head) != rev {
			t.Fatalf("head of %s: %v", rev, err)
		}
	}
	return c
}

func packsIn(t *testing.T, s Store, scope string) []packHead {
	t.Helper()
	revs, err := s.Discover(context.Background(), KindPack, scope)
	if err != nil {
		t.Fatal(err)
	}
	var out []packHead
	for _, rev := range revs {
		b, err := s.FetchHead(context.Background(), KindPack, scope, rev)
		if err != nil {
			t.Fatal(err)
		}
		h, err := decodePackHead(b)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, h)
	}
	return out
}

// A device that fetched many heads one by one packs them, and the next
// device that has not seen them reads them from the pack.
func TestPacksServeHeadsTheNextDeviceLacks(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := newCountingLocal(t)
	publishControls(t, s, 0, 100)
	first := readAll(t, s, t.TempDir())
	if s.heads[KindControl] != 100 {
		t.Fatalf("first device fetched %d heads", s.heads[KindControl])
	}
	if err := MaintainPacks(ctx, first); err != nil {
		t.Fatal(err)
	}
	if packs := packsIn(t, s.Store, ""); len(packs) != 1 || packs[0].total != 100 || packs[0].base != "" {
		t.Fatalf("packs = %+v", packs)
	}
	clear(s.heads)
	second := readAll(t, s, t.TempDir())
	if s.heads[KindControl] != packAfterMisses || s.heads[KindPack] != 1 {
		t.Fatalf("second device fetched %v", s.heads)
	}
	// Having packed nothing one by one, it adds no pack.
	if err := MaintainPacks(ctx, second); err != nil {
		t.Fatal(err)
	}
	if packs := packsIn(t, s.Store, ""); len(packs) != 1 {
		t.Fatalf("%d packs", len(packs))
	}
}

// A writer adds a pack of only what the chain lacks, on top of it, until the
// chain is maxPackDepth long; then it packs everything again.
func TestPacksExtendTheChainThenStartOver(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := newCountingLocal(t)
	n := 0
	for round := range maxPackDepth + 1 {
		publishControls(t, s, n, minPackHeads)
		n += minPackHeads
		if err := MaintainPacks(ctx, readAll(t, s, t.TempDir())); err != nil {
			t.Fatal(err)
		}
		c := WithHeadCache(s, t.TempDir(), NewHeadMemory()).(*headCache)
		p, err := loadPacks(ctx, c, "")
		if err != nil || p == nil || p.total != uint64(n) {
			t.Fatalf("round %d: chain %+v %v", round, p, err)
		}
		want := round + 1
		if round == maxPackDepth {
			want = 1
		}
		if p.depth != want {
			t.Fatalf("round %d: depth %d, want %d", round, p.depth, want)
		}
	}
}

// A pack is only a copy: one that is damaged, lies about its contents or
// holds heads under other names is set aside, the heads come one by one, and
// a pack never answers for a revision the listing does not show.
func TestPacksCarryNoAuthority(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	good := packEntry{kind: KindControl, head: []byte("control one")}
	good.rev = digest.SHA384.FromBytes(good.head)
	payload := encodePackPayload([]packEntry{good})
	for name, tc := range map[string]struct {
		head    packHead
		payload []byte
	}{
		"payload swapped": {packHead{total: 1, count: 1, payload: sha512.Sum384([]byte("other"))}, payload},
		"count lies":      {packHead{total: 2, count: 2, payload: sha512.Sum384(payload)}, payload},
		"missing base":    {packHead{total: 2, count: 1, base: digest.SHA384.FromString("base"), payload: sha512.Sum384(payload)}, payload},
		"kind of a scope": {packHead{total: 1, count: 1, payload: sha512.Sum384(append([]byte{'s'}, payload[1:]...))}, append([]byte{'s'}, payload[1:]...)},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newCountingLocal(t)
			publishControls(t, s, 0, minPackHeads)
			head := tc.head.encode()
			if err := s.Publish(ctx, Object{Kind: KindPack, Rev: digest.SHA384.FromBytes(head), Head: head, Payload: tc.payload}); err != nil {
				t.Fatal(err)
			}
			readAll(t, s, t.TempDir())
			if s.heads[KindControl] != minPackHeads {
				t.Fatalf("fetched %d heads one by one", s.heads[KindControl])
			}
		})
	}
	// A valid pack holding a head storage no longer lists does not bring it back.
	s := newCountingLocal(t)
	revs := publishControls(t, s, 0, minPackHeads+1)
	if err := MaintainPacks(ctx, readAll(t, s, t.TempDir())); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, KindControl, "", revs[0]); err != nil {
		t.Fatal(err)
	}
	c := readAll(t, s, t.TempDir())
	if _, err := c.FetchHead(ctx, KindControl, "", revs[0]); err == nil {
		t.Fatal("a pack brought back a deleted head")
	}
}

func TestPackEncodingIsStrict(t *testing.T) {
	t.Parallel()
	h := packHead{total: 3, count: 1, base: digest.SHA384.FromString("base"), payload: sha512.Sum384([]byte("p"))}
	got, err := decodePackHead(h.encode())
	if err != nil || got != h {
		t.Fatalf("round trip: %+v %v", got, err)
	}
	for name, b := range map[string][]byte{
		"trailing":     append(h.encode(), 0),
		"short":        h.encode()[:10],
		"magic":        append([]byte("EPK2"), h.encode()[4:]...),
		"zero count":   packHead{total: 1, payload: h.payload}.encode(),
		"base, total":  packHead{total: 1, count: 1, base: h.base, payload: h.payload}.encode(),
		"total, count": packHead{total: 2, count: 1, payload: h.payload}.encode(),
	} {
		if _, err := decodePackHead(b); err == nil {
			t.Errorf("%s: decoded", name)
		}
	}
	entries := []packEntry{{kind: KindKeys, head: []byte("k")}, {kind: KindState, head: []byte("s")}}
	payload := encodePackPayload(entries)
	if got, err := decodePackPayload(payload, "0123456789abcdef0123456789abcdef", 2); err != nil || len(got) != 2 || !bytes.Equal(got[1].head, []byte("s")) {
		t.Fatalf("payload: %+v %v", got, err)
	}
	if _, err := decodePackPayload(payload, "", 2); err == nil {
		t.Fatal("a pack of the workspace-wide objects held a key bundle")
	}
	if _, err := decodePackPayload(payload[:len(payload)-1], "0123456789abcdef0123456789abcdef", 2); err == nil {
		t.Fatal("a cut payload decoded")
	}
}

// The heads of one operation are fetched concurrently and through several
// stores over one cache directory: the pack chain is read once.
func TestPacksLoadOncePerDirectory(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := newCountingLocal(t)
	publishControls(t, s, 0, minPackHeads+packAfterMisses)
	if err := MaintainPacks(ctx, readAll(t, s, t.TempDir())); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	var payloads atomic.Int32
	counted := &payloadCounter{Store: s, n: &payloads}
	first := WithHeadCache(counted, dir, NewHeadMemory())
	revs, err := first.Discover(ctx, KindControl, "")
	if err != nil {
		t.Fatal(err)
	}
	// Warm up past packAfterMisses, then fetch the rest at once.
	for _, rev := range revs[:packAfterMisses] {
		if _, err := first.FetchHead(ctx, KindControl, "", rev); err != nil {
			t.Fatal(err)
		}
	}
	var wg sync.WaitGroup
	for _, rev := range revs[packAfterMisses : len(revs)/2] {
		wg.Go(func() {
			if _, err := first.FetchHead(ctx, KindControl, "", rev); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if payloads.Load() != 1 {
		t.Fatalf("concurrent fetches read %d pack payloads", payloads.Load())
	}
	// A second store over the same directory reads the rest from the heads
	// the first kept on disk from the chain.
	clear(s.heads)
	second := WithHeadCache(counted, dir, NewHeadMemory())
	if _, err := second.Discover(ctx, KindControl, ""); err != nil {
		t.Fatal(err)
	}
	for _, rev := range revs[len(revs)/2:] {
		if _, err := second.FetchHead(ctx, KindControl, "", rev); err != nil {
			t.Fatal(err)
		}
	}
	if payloads.Load() != 1 || s.heads[KindControl] != 0 || s.heads[KindPack] != 0 {
		t.Fatalf("second store read %d payloads, fetched %v", payloads.Load(), s.heads)
	}
}

type payloadCounter struct {
	Store
	n *atomic.Int32
}

func (p *payloadCounter) OpenPayload(ctx context.Context, kind Kind, scope string, rev digest.Digest) (io.ReadCloser, error) {
	if kind == KindPack {
		p.n.Add(1)
	}
	return p.Store.OpenPayload(ctx, kind, scope, rev)
}

// A pack's heads go to disk only when a listing shows them: a pack naming
// heads storage does not list writes no file for them.
func TestPacksKeepOnlyListedHeads(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := newCountingLocal(t)
	revs := publishControls(t, s, 0, minPackHeads+packAfterMisses)
	var entries []packEntry
	for _, rev := range revs {
		head, err := s.FetchHead(ctx, KindControl, "", rev)
		if err != nil {
			t.Fatal(err)
		}
		entries = append(entries, packEntry{kind: KindControl, rev: rev, head: head})
	}
	stray := []byte("control nobody listed")
	entries = append(entries, packEntry{kind: KindControl, rev: digest.SHA384.FromBytes(stray), head: stray})
	if _, err := publishPack(ctx, s.Store, "", nil, entries); err != nil {
		t.Fatal(err)
	}
	clear(s.heads)
	dir := t.TempDir()
	readAll(t, s, dir)
	if s.heads[KindPack] != 1 {
		t.Fatalf("pack not loaded: %v", s.heads)
	}
	if _, err := os.Stat(filepath.Join(dir, digest.SHA384.FromBytes(stray).Encoded())); !os.IsNotExist(err) {
		t.Fatalf("unlisted head written: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, revs[len(revs)-1].Encoded())); err != nil {
		t.Fatalf("listed head not kept: %v", err)
	}
}
