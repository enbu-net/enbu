package clock

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestFakeFiresTimersInExpiryOrderAtTheirExpiry(t *testing.T) {
	t.Parallel()
	start := time.Unix(1000, 0)
	c := NewFakeAt(start)
	late, early := c.NewTimer(2*time.Second), c.NewTimer(time.Second)
	c.Advance(time.Second - time.Nanosecond)
	select {
	case <-early.Chan():
		t.Fatal("fired early")
	default:
	}
	c.Advance(5 * time.Second)
	if got := <-early.Chan(); !got.Equal(start.Add(time.Second)) {
		t.Fatalf("early fired at %v", got)
	}
	if got := <-late.Chan(); !got.Equal(start.Add(2 * time.Second)) {
		t.Fatalf("late fired at %v", got)
	}
	if !c.Now().Equal(start.Add(6*time.Second - time.Nanosecond)) {
		t.Fatalf("now = %v", c.Now())
	}
}

func TestFakeStopAndExpiredTimers(t *testing.T) {
	t.Parallel()
	c := NewFake()
	timer := c.NewTimer(time.Second)
	if !timer.Stop() || timer.Stop() {
		t.Fatal("Stop reports a pending timer once")
	}
	c.Advance(time.Hour)
	select {
	case <-timer.Chan():
		t.Fatal("a stopped timer fired")
	default:
	}
	done := c.NewTimer(0)
	if got := <-done.Chan(); !got.Equal(c.Now()) || done.Stop() {
		t.Fatal("a zero timer fires at once and cannot be stopped")
	}
}

func TestFakeBlockUntilContext(t *testing.T) {
	t.Parallel()
	c := NewFake()
	if err := c.BlockUntilContext(t.Context(), 0); err != nil {
		t.Fatal(err)
	}
	ready := make(chan error, 1)
	go func() { ready <- c.BlockUntilContext(t.Context(), 2) }()
	c.NewTimer(time.Second)
	c.NewTimer(time.Second)
	if err := <-ready; err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := c.BlockUntilContext(ctx, 3); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled wait: %v", err)
	}
}

func TestSystemClockTimer(t *testing.T) {
	t.Parallel()
	timer := New().NewTimer(time.Millisecond)
	<-timer.Chan()
	if timer.Stop() {
		t.Fatal("a fired timer reports stopped")
	}
}
