package next_test

import (
	"testing"

	"github.com/enbu-net/enbu/pkg/next"
	"github.com/enbu-net/enbu/pkg/next/store"
)

func TestCompactionAcrossSleepAndHandover(t *testing.T) {
	t.Parallel()
	f := setup(t)
	b := f.newDevice()
	f.join(b, f.s, next.Writer)
	f.restart(b)
	_, err := f.admin.Share(f.ctx, f.s, write("unchanged", ""))
	ok(t, err)
	for range 68 {
		ok(t, f.admin.Cut(f.ctx, f.s))
	}
	f.prune(7)
	roots, err := f.repo.List(f.ctx, "r-")
	ok(t, err)
	if len(roots) != 7 {
		t.Fatalf("expected genesis, boundary and tail, got %d", len(roots))
	}
	f.restart(b)
	if string(f.read(b, secretFile)) != "unchanged" {
		t.Fatal("cold resume mismatch")
	}
	g := f.newDevice()
	proof, err := g.Request(f.ctx, next.Scope{})
	ok(t, err)
	ok(t, f.admin.DesignateRecovery(f.ctx, proof, g.Device()))
	ok(t, g.TakeOver(f.ctx, f.admin.Device()))
	f.admin = g
	for range 123 {
		ok(t, g.Cut(f.ctx, f.s))
	}
	f.prune(7)
	fresh, err := next.OpenAt(f.ctx, f.repo, store.NewMemory(), b.keys, g.Pin())
	ok(t, err)
	if fresh.Info().Owner != g.Device() {
		t.Fatal("handover was skipped")
	}
	f.restart(b)
	if b.Info().Number != g.Info().Number {
		t.Fatal("stale after handover")
	}
}

func TestCompactionRejectsAnotherPin(t *testing.T) {
	t.Parallel()
	f := setup(t)
	b := f.newDevice()
	ok(t, f.admin.Cut(f.ctx, f.s))
	f.restart(b)
	// Corrupting the retained proof makes the missing intermediate
	// checkpoint unusable. An earlier valid genesis cannot replace it.
	for range 63 {
		ok(t, f.admin.Cut(f.ctx, f.s))
	}
	f.prune(32)
	slot := "r-00000000000000000064"
	raw, err := f.repo.Read(slot)
	ok(t, err)
	raw[len(raw)-1] ^= 1
	ok(t, f.repo.Write(slot, raw))
	_, err = next.Open(f.ctx, f.repo, b.local, b.keys, b.Genesis())
	want(t, err, next.ErrFork)
}

// The last pin immediately before a retained boundary has its successor
// present, but the pin itself has disappeared. Check every offset.
func TestAllSleepPositions(t *testing.T) {
	t.Parallel()
	f := setup(t)
	b := f.newDevice()
	pins := make([][]byte, 64)
	for i := range pins {
		f.restart(b)
		data, err := b.local.Read("journal")
		ok(t, err)
		pins[i] = data
		ok(t, f.admin.Cut(f.ctx, f.s))
	}
	f.prune(7)
	for i, pin := range pins {
		j := store.NewMemory()
		ok(t, j.Write("journal", pin))
		c, err := next.Open(f.ctx, f.repo, j, b.keys, f.admin.Genesis())
		if err != nil || c.Info().Number != 64 {
			t.Fatalf("offset %d: %v", i, err)
		}
	}
}

func TestTrustedInviteStartsAtSignedTip(t *testing.T) {
	t.Parallel()
	f := setup(t)
	for range 65 {
		ok(t, f.admin.Cut(f.ctx, f.s))
	}
	r := &measured{Memory: f.repo}
	invited, err := next.OpenAt(f.ctx, r, store.NewMemory(), keys(t), f.admin.Pin())
	ok(t, err)
	if r.controls > 6 || invited.Info().Number != 65 {
		t.Fatal("bootstrap walked full history", r.controls)
	}
	pin := f.admin.Pin()
	pin.Head[0] ^= 1
	_, err = next.OpenAt(f.ctx, r, store.NewMemory(), keys(t), pin)
	want(t, err, next.ErrFork)
}
