// Package clock defines the application's time dependency. time.Time and
// time.Duration remain value types; reading time and scheduling work use Clock.
package clock

import (
	"context"
	"sync"
	"time"
)

// Clock reads the time and starts timers. New is the system clock; Fake is
// the one tests move by hand.
type Clock interface {
	Now() time.Time
	NewTimer(d time.Duration) Timer
}

// Timer delivers the time on Chan once its duration has passed, unless
// stopped first. Stop reports whether it stopped a timer that had not fired.
type Timer interface {
	Chan() <-chan time.Time
	Stop() bool
}

func New() Clock { return systemClock{} }

type systemClock struct{}

// The system clock is the one place that reads real time.
func (systemClock) Now() time.Time { return time.Now() } //nolint:forbidigo // the boundary itself

func (systemClock) NewTimer(d time.Duration) Timer {
	return systemTimer{time.NewTimer(d)} //nolint:forbidigo // the boundary itself
}

type systemTimer struct{ *time.Timer }

func (t systemTimer) Chan() <-chan time.Time { return t.C }

// Wait waits for d on c or context cancellation. Cancellation takes precedence
// if ctx is already done when the timer completion is observed, including when
// both signals are ready. It returns ctx.Err() in that case, otherwise nil.
func Wait(ctx context.Context, c Clock, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	timer := c.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.Chan():
		return ctx.Err()
	}
}

type deadlineContext struct {
	context.Context
	deadline time.Time
	done     chan struct{}
	mu       sync.Mutex
	err      error
}

func (c *deadlineContext) Deadline() (time.Time, bool) { return c.deadline, true }
func (c *deadlineContext) Done() <-chan struct{}       { return c.done }
func (c *deadlineContext) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

func WithTimeout(parent context.Context, c Clock, d time.Duration) (context.Context, context.CancelFunc) {
	return WithDeadline(parent, c, c.Now().Add(d))
}

// WithDeadline preserves both parent Err and Cause, and expires on c, so a
// Fake clock decides when the deadline passes.
func WithDeadline(parent context.Context, c Clock, deadline time.Time) (context.Context, context.CancelFunc) {
	if earlier, ok := parent.Deadline(); ok && earlier.Before(deadline) {
		deadline = earlier
	}
	base, cancelCause := context.WithCancelCause(context.WithoutCancel(parent))
	ctx := &deadlineContext{Context: base, deadline: deadline, done: make(chan struct{})}
	finish := func(err, cause error) {
		ctx.mu.Lock()
		defer ctx.mu.Unlock()
		if ctx.err == nil {
			ctx.err = err
			cancelCause(cause)
			// A separate Done keeps standard derived contexts from bypassing
			// our Err and inheriting the base cancel context's Canceled value.
			close(ctx.done)
		}
	}
	cancel := func() { finish(context.Canceled, context.Canceled) }
	if err := parent.Err(); err != nil {
		finish(err, context.Cause(parent))
		return ctx, cancel
	}
	duration := deadline.Sub(c.Now())
	if duration <= 0 {
		finish(context.DeadlineExceeded, context.DeadlineExceeded)
		return ctx, cancel
	}
	timer := c.NewTimer(duration)
	go func() {
		defer timer.Stop()
		select {
		case <-parent.Done():
			finish(parent.Err(), context.Cause(parent))
		case <-timer.Chan():
			finish(context.DeadlineExceeded, context.DeadlineExceeded)
		case <-ctx.Done():
		}
	}()
	return ctx, cancel
}
