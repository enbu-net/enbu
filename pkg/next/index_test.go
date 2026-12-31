package next

import (
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"testing"

	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/signing"

	"github.com/enbu-net/enbu/pkg/artifact"
	wire "github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

type pageStore struct {
	Remote
	pages          map[string][]byte
	reads, creates int
	transferred    int64
}

func (p *pageStore) Get(_ context.Context, k string) ([]byte, error) {
	b, ok := p.pages[k]
	if !ok {
		return nil, ErrAbsent
	}
	p.reads++
	p.transferred += int64(len(b))
	return bytes.Clone(b), nil
}
func (p *pageStore) Create(_ context.Context, k string, b []byte) error {
	if old, exists := p.pages[k]; exists && !bytes.Equal(old, b) {
		return ErrFork
	}
	p.pages[k] = bytes.Clone(b)
	p.creates++
	return nil
}

func seedIndex(t *testing.T, n int) *view {
	t.Helper()
	return seedIndexForScope(t, n, Scope{42})
}

func seedIndexForScope(t *testing.T, n int, scope Scope) *view {
	t.Helper()
	v := emptyView(scope)
	v.key = bytes.Repeat([]byte{5}, 32)
	v.snap.Label = "assets"
	for i := range n {
		name := fmt.Sprintf("photo-%08d.bin", i)
		id := fileID(v.scope, name)
		digest := hash([]byte(name))
		d := stream{ID: digest, Size: 1 << 20, Key: make([]byte, 32)}
		x, err := d.value(name)
		if err != nil {
			t.Fatal(err)
		}
		k := wire.VersionID{Artifact: id, Commit: wire.StatementID(digest)}
		v.live[k] = &wire.SnapshotCandidate{Version: k, Author: DeviceID{3}, Value: x}
		v.names[id] = name
	}
	return v
}

func inspectIndex(t *testing.T, n int) {
	t.Helper()
	p := &pageStore{pages: map[string][]byte{}}
	c := &Client{remote: p}
	v := seedIndex(t, n)
	if err := c.writePages(t.Context(), v); err != nil {
		t.Fatal(err)
	}
	b, err := artifact.EncodeBounded(&v.snap, maxFrame)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("files=%d size=1MiB each (metadata only), root=%d bytes leaves=%d ciphertext=%d bytes", n, len(b), p.creates, p.transferred)
	restore := func(k string) *view {
		w := emptyView(v.scope)
		w.key = bytes.Repeat([]byte{5}, 32)
		if err := artifact.DecodeBounded(b, &w.snap, maxFrame); err != nil {
			t.Fatal(err)
		}
		if err := c.loadPages(t.Context(), w, k); err != nil {
			t.Fatal(err)
		}
		return w
	}
	const name = "photo-00000123.bin"
	p.reads, p.transferred = 0, 0
	one := restore(v.route(fileID(v.scope, name)))
	if _, err := one.choose(name, ID{}); err != nil || p.reads != 1 {
		t.Fatal("point read", p.reads, err)
	}
	t.Logf("point read %d page, %d bytes", p.reads, p.transferred)
	one.close()
	v.close()
	w := restore("")
	if len(w.live) != n {
		t.Fatal("lost rows", len(w.live))
	}
	p.creates = 0
	x, err := w.choose(name, ID{})
	if err != nil {
		t.Fatal(err)
	}
	x.Material.Inline = bytes.Clone(x.Material.Inline)
	d, err := descriptor(x)
	if err != nil {
		t.Fatal(err)
	}
	d.Size++
	x2, err := d.value(name)
	if err != nil {
		t.Fatal(err)
	}
	*x = *x2
	if err = c.writePages(t.Context(), w); err != nil {
		t.Fatal(err)
	}
	if p.creates != 1 || len(w.retired) != 1 {
		t.Fatal("rewrite amplification", p.creates, len(w.retired))
	}
	t.Logf("rewrote %d leaf, retired %d", p.creates, len(w.retired))
	w.close()
}

func TestPartitionedIndex(t *testing.T) { t.Parallel(); inspectIndex(t, 4300) }

func makeWriter(t *testing.T, v *view) *Client {
	t.Helper()
	pair, err := age.GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	seed := make([]byte, signing.SoftwareSeedSize)
	rand.Read(seed)
	sk, err := signing.NewSoftwareSigner(seed)
	clear(seed)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sk.Close() })
	raw, id, err := wire.EncodeDeviceCard(sk.Public(), pair.PublicKey, maxFrame)
	if err != nil {
		t.Fatal(err)
	}
	card, _, err := wire.DecodeDeviceCard(raw, maxFrame)
	if err != nil {
		t.Fatal(err)
	}
	v.members[id] = &member{Role: Writer, Card: card}
	return &Client{state: journal{Genesis: ID{13}}, id: id, keys: Keys{Signer: sk}, card: card}
}

type meteredParts struct {
	Remote
	Journal
	base      string
	remaining uint64
	batches   int
}

func (m *meteredParts) Write(key string, data []byte) error {
	if key != journalName || len(data) > 64<<10 {
		return ErrLimit
	}
	return nil
}

func (m *meteredParts) Delete(ctx context.Context, k string) error {
	return m.DeleteParts(ctx, []string{k})
}
func (m *meteredParts) DeleteParts(_ context.Context, keys []string) error {
	if len(keys) > AutoDeletes {
		return ErrLimit
	}
	for _, k := range keys {
		if m.remaining == 0 || k != part(m.base, m.remaining-1) {
			return ErrInvalid
		}
		m.remaining--
	}
	m.batches++
	return nil
}

// Exercise the actual discard cursor and encrypted journal with a virtual
// prefix. No allocation, transfer or deletion of 900 GiB of file bodies.
func TestSweep900GiBRange(t *testing.T) {
	t.Parallel()
	v := emptyView(Scope{9})
	c := makeWriter(t, v)
	v.anchor = ID{7}
	v.access = ID{3}
	d := c.fresh(v, "archive")
	d.Size = 900 << 30
	r := &meteredParts{base: prefix(v.scope, d.ID), remaining: partCount(d.Size) + 1}
	c.remote, c.local = r, r
	c.pinned = &control{Scopes: map[Scope]ID{v.scope: v.anchor}}
	c.state.Upload = &transfer{Scope: v.scope, Anchor: v.anchor, Access: v.access, Name: "archive", Stream: d}
	p, _ := c.Progress()
	if err := c.Cancel(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	for c.CleanupRemaining() > 0 {
		n, err := c.SweepCancelled(t.Context(), AutoDeletes)
		if err != nil || n == 0 || n > AutoDeletes {
			t.Fatal("stalled", n, err)
		}
	}
	if r.remaining != 0 || r.batches != 451 {
		t.Fatal("wrong sweep", r.remaining, r.batches)
	}
	t.Logf("900 GiB virtual prefix, %d deletion batches incl. uncertain PUT", r.batches)
}
