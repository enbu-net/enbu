package main

import (
	"math/bits"
	"testing"
)

// The skip path never exceeds ⌈log₂ k⌉ + 1 Anchors and lands on the pin.
func TestHopsBound(t *testing.T) {
	for p := 0; p < 40; p++ {
		for k := 1; k < 3000; k++ {
			h := hops(p+k, p)
			if len(h) > bits.Len(uint(k)) {
				t.Fatalf("pin %d, k %d: %d hops", p, k, len(h))
			}
			last := h[len(h)-1]
			if d := last - p; d&(d-1) != 0 {
				t.Fatalf("pin %d, k %d: last hop %d is no skip link from the pin", p, k, last)
			}
		}
	}
}

// Batched catch-up grows only by the probe rounds (log16 k): at most 12
// round trips up to k = 1,000 with the default concurrency, never more than
// the specified procedure.
func TestBackRoundTrips(t *testing.T) {
	for _, b := range Back(100, []int{1, 10, 100, 1000}) {
		if b.Batch.Rounds > 12 || b.Batch.Rounds > b.Spec.Rounds {
			t.Errorf("k %d: %d round trips batched, %d as specified", b.K, b.Batch.Rounds, b.Spec.Rounds)
		}
		if b.Walked > bits.Len(uint(b.K)) {
			t.Errorf("k %d: walked %d Anchors", b.K, b.Walked)
		}
	}
}

// A sync that finds nothing costs 1 + 2S + ⌈I / P⌉ requests
// (performance.md).
func TestSyncIdle(t *testing.T) {
	for _, c := range []struct{ s, inbox, want int }{{20, 95, 42}, {20, 250, 44}, {1, 0, 4}} {
		if got := SyncIdle(c.s, c.inbox, ghcrPage).Total(); got != c.want {
			t.Errorf("S %d, I %d: %d requests, want %d", c.s, c.inbox, got, c.want)
		}
	}
}

// Membership changes cost O(log N): from 1,000 to 10,000 people the
// Authority's write grows by less than the indexes' share, and a member's
// download stays within 100 KB.
func TestMembershipScales(t *testing.T) {
	old := seatsPerPage
	seatsPerPage = 64
	defer func() { seatsPerPage = old }()
	a, b := Membership(1000), Membership(10000)
	if b.Add.Meter.Up > 2*a.Add.Meter.Up {
		t.Errorf("add: %d bytes at 1,000, %d at 10,000", a.Add.Meter.Up, b.Add.Meter.Up)
	}
	if b.MemberAdd.MaxBytes > 100_000 {
		t.Errorf("member download %d bytes at 10,000", b.MemberAdd.MaxBytes)
	}
	if a.MemberRemove.Rounds != b.MemberRemove.Rounds {
		t.Errorf("member round trips %d at 1,000, %d at 10,000", a.MemberRemove.Rounds, b.MemberRemove.Rounds)
	}
}

// With deletes keeping up, the Inbox stays at one day's Commits plus 2S.
func TestInboxSteady(t *testing.T) {
	if r := Inbox(55, 20, 86400, ghcrPage); r.Backlog != 0 || r.Pages != 1 {
		t.Errorf("%+v", r)
	}
	if r := Inbox(50000, 20, 12000, ghcrPage); r.Backlog == 0 {
		t.Errorf("deletes below the need must leave a backlog: %+v", r)
	}
}

// An addition writes the new devices' cards with its Anchor, a removal none.
func TestAddWritesCards(t *testing.T) {
	r := Membership(100)
	if got, want := r.Add.Objects["device cards"], devicesEach*cardSize; got != want {
		t.Errorf("add: %d bytes of cards, want %d", got, want)
	}
	if got := r.Remove.Objects["device cards"]; got != 0 {
		t.Errorf("remove: %d bytes of cards", got)
	}
}

// A returning device reads the current seat index too, and no index or
// page it already holds.
func TestBackReadsSeats(t *testing.T) {
	st := newStore()
	sc := newScope(st, "s", 100, 101, devicesEach, 1, seatsPerPage)
	d := &Device{cache: snapshotCache(st), pin: sc.Newest(), leaf: 0}
	sc.AddPerson(devicesEach)
	seats := sc.idx[1]
	d.CatchUp(sc, Spec)
	if !d.cache[seats] {
		t.Error("the current seat index was not read")
	}
	if m := d.CatchUp(sc, Spec); m.Requests[reqBlob] != 0 {
		t.Errorf("%d blobs read with nothing new", m.Requests[reqBlob])
	}
}

// A new device learns its leaf from its seat page before it can ask for its
// path, which costs one round trip more than for a device with a pin.
func TestNewDeviceReadsSeatFirst(t *testing.T) {
	st := newStore()
	sc := newScope(st, "s", 100, 101, devicesEach, 1, seatsPerPage)
	rounds := func(pin int) int {
		m := newMeter()
		(&Device{cache: Cache{}, pin: pin, leaf: 0}).openKeys(sc, m, sc.Newest())
		return m.Rounds
	}
	_, _ = sc.AddPerson(devicesEach)
	if fresh, back := rounds(-1), rounds(0); fresh != back+1 {
		t.Errorf("new device %d round trips, returning %d", fresh, back)
	}
}
