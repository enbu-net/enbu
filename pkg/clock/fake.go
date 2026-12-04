package clock

import (
	"context"
	"slices"
	"sync"
	"time"
)

// Fake is a Clock that moves only when Advance is called. A timer fires during
// the Advance that reaches its expiry, in expiry order, and Now reads that
// expiry while it fires.
type Fake struct {
	mu       sync.Mutex
	now      time.Time
	timers   []*fakeTimer // pending, sorted by expiry
	blockers []fakeBlocker
}

type fakeBlocker struct {
	count int
	ready chan struct{}
}

type fakeTimer struct {
	clock  *Fake
	c      chan time.Time
	expiry time.Time
}

// fakeEpoch is where NewFake starts, so a test reads the same times on every run.
var fakeEpoch = time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)

// NewFake starts at a fixed time; NewFakeAt at a chosen one.
func NewFake() *Fake { return NewFakeAt(fakeEpoch) }

func NewFakeAt(t time.Time) *Fake { return &Fake{now: t} }

func (f *Fake) Now() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.now
}

// NewTimer starts a timer; one of d <= 0 has already fired.
func (f *Fake) NewTimer(d time.Duration) Timer {
	t := &fakeTimer{clock: f, c: make(chan time.Time, 1)}
	f.mu.Lock()
	defer f.mu.Unlock()
	if d <= 0 {
		t.c <- f.now
		return t
	}
	t.expiry = f.now.Add(d)
	f.timers = append(f.timers, t)
	slices.SortStableFunc(f.timers, func(a, b *fakeTimer) int { return a.expiry.Compare(b.expiry) })
	f.blockers = slices.DeleteFunc(f.blockers, func(b fakeBlocker) bool {
		if b.count <= len(f.timers) {
			close(b.ready)
			return true
		}
		return false
	})
	return t
}

// Advance moves the clock forward by d, firing every timer it passes.
func (f *Fake) Advance(d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	end := f.now.Add(d)
	for len(f.timers) > 0 && !end.Before(f.timers[0].expiry) {
		t := f.timers[0]
		f.timers = f.timers[1:]
		f.now = t.expiry
		t.c <- f.now // buffered, and a timer fires once
	}
	f.now = end
}

// BlockUntilContext waits until at least n timers are pending, or ctx ends.
func (f *Fake) BlockUntilContext(ctx context.Context, n int) error {
	f.mu.Lock()
	if len(f.timers) >= n {
		f.mu.Unlock()
		return nil
	}
	b := fakeBlocker{count: n, ready: make(chan struct{})}
	f.blockers = append(f.blockers, b)
	f.mu.Unlock()
	select {
	case <-b.ready:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (t *fakeTimer) Chan() <-chan time.Time { return t.c }

func (t *fakeTimer) Stop() bool {
	f := t.clock
	f.mu.Lock()
	defer f.mu.Unlock()
	i := slices.Index(f.timers, t)
	if i < 0 {
		return false
	}
	f.timers = slices.Delete(f.timers, i, i+1)
	return true
}
