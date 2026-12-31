package next_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/next"
	"github.com/enbu-net/enbu/pkg/next/store"
)

// The barrier can interrupt either side of a durable remote create.
// Data and client journals survive the simulated process restarts.
type deliveryBarrier struct {
	*store.Memory
	prefix                  string
	hit                     func()
	after, full, unreadable bool
	deletes, attempts       int
}

func (r *deliveryBarrier) Create(ctx context.Context, key string, body []byte) error {
	if r.full {
		return next.ErrFull
	}
	if r.hit == nil || !strings.HasPrefix(key, r.prefix) {
		return r.Memory.Create(ctx, key, body)
	}
	hit := r.hit
	r.hit = nil
	r.attempts++
	if r.after {
		if err := r.Memory.Create(ctx, key, body); err != nil {
			return err
		}
	}
	hit()
	if r.full {
		return next.ErrFull
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return r.Memory.Create(ctx, key, body)
}

func (r *deliveryBarrier) Get(ctx context.Context, key string) ([]byte, error) {
	if r.unreadable && r.hit == nil && strings.HasPrefix(key, r.prefix) {
		return nil, errOffline
	}
	return r.Memory.Get(ctx, key)
}

func (r *deliveryBarrier) Delete(ctx context.Context, k string) error {
	r.deletes++
	return r.Memory.Delete(ctx, k)
}

func (f *team) reconnect(d *device, r next.Remote) {
	f.t.Helper()
	c, err := next.Open(f.ctx, r, d.local, d.keys, next.ID{})
	ok(f.t, err)
	d.Client = c
}

func TestPauseAtPublication(t *testing.T) {
	t.Parallel()
	for _, after := range []bool{false, true} {
		for _, unreadable := range []bool{false, true} {
			t.Run(fmt.Sprintf("accepted=%t/offline=%t", after, unreadable), func(t *testing.T) {
				t.Parallel()
				f := setup(t)
				peer := f.newDevice()
				f.join(peer, f.s, next.Reader)
				ctx, stop := context.WithCancel(f.ctx)
				defer stop()
				r := &deliveryBarrier{Memory: f.repo, prefix: "e-", hit: stop, after: after, unreadable: unreadable}
				f.reconnect(f.admin, r)
				e := next.Edit{Name: secretFile, Anchor: f.status(f.admin).Anchor}
				id, err := f.admin.Upload(ctx, f.s, e, strings.NewReader("held"))
				switch {
				case unreadable:
					want(t, err, next.ErrUncertain)
				case after:
					ok(t, err)
				default:
					want(t, err, next.ErrPaused)
				}
				if r.attempts != 1 {
					t.Fatal("missed fault")
				}
				for range 3 {
					f.restart(f.admin)
					m, err := f.admin.Maintain(f.ctx)
					ok(t, err)
					if m.Retried != 0 || (len(f.status(peer).Files) != 0) != after {
						t.Fatal("stop changed after restart")
					}
				}
				if !after {
					drafts := f.admin.Drafts()
					if len(drafts) != 1 || !drafts[0].Paused || !drafts[0].Remote {
						t.Fatal("no manual resume")
					}
					ok(t, f.admin.Send(f.ctx, id))
				}
				if string(f.read(peer, secretFile)) != "held" {
					t.Fatal("wrong shared contents")
				}
				ok(t, f.admin.Cut(f.ctx, f.s))
				if len(f.admin.Pending()) != 0 {
					t.Fatal("receipt did not retire draft")
				}
			})
		}
	}
}

func TestInterruptedRoleChange(t *testing.T) {
	t.Parallel()
	for _, after := range []bool{false, true} {
		for _, unreadable := range []bool{false, true} {
			t.Run(fmt.Sprintf("accepted=%t/offline=%t", after, unreadable), func(t *testing.T) {
				t.Parallel()
				f := setup(t)
				d := f.newDevice()
				f.join(d, f.s, next.Reader)
				ctx, stop := context.WithCancel(f.ctx)
				defer stop()
				r := &deliveryBarrier{Memory: f.repo, prefix: "r-", hit: stop, after: after, unreadable: unreadable}
				f.reconnect(f.admin, r)
				err := f.admin.SetRoleAt(ctx, f.s, f.status(f.admin).Anchor, d.Device(), next.Reader, next.Writer)
				switch {
				case unreadable:
					want(t, err, next.ErrUncertain)
				case after:
					ok(t, err)
				default:
					want(t, err, context.Canceled)
				}
				for range 3 {
					f.restart(f.admin)
					_, err = f.admin.Listing(f.ctx, f.s)
					ok(t, err)
					_, err = f.admin.Maintain(f.ctx)
					ok(t, err)
					if (f.status(d).Members[d.Device()] == next.Writer) != after {
						t.Fatal("role changed after interruption")
					}
				}
			})
		}
	}
}

func TestAuditMemberTakeoverOverlap(t *testing.T) {
	t.Parallel()
	f := setup(t)
	g := f.newDevice()
	req, err := g.Request(f.ctx, next.Scope{})
	ok(t, err)
	ok(t, f.admin.DesignateRecovery(f.ctx, req, g.Device()))
	r := &deliveryBarrier{Memory: f.repo, prefix: "r-"}
	f.reconnect(g, r)
	_, err = f.admin.Share(f.ctx, f.s, write("ordinary change", ""))
	ok(t, err)
	for range next.IdleTicks - 1 {
		m, e := f.admin.Maintain(f.ctx)
		ok(t, e)
		if m.Advanced {
			t.Fatal("advanced too soon")
		}
	}
	r.hit = func() {
		m, e := f.admin.Maintain(f.ctx)
		ok(t, e)
		if !m.Advanced {
			t.Fatal("expected checkpoint")
		}
	}
	want(t, g.TakeOver(f.ctx, f.admin.Device()), next.ErrConflict)
	for range 3 {
		f.restart(g)
		if f.status(g).Members[g.Device()] != next.Recovery {
			t.Fatal("lost authorized recovery after race")
		}
	}
	ok(t, g.TakeOver(f.ctx, f.admin.Device()))
	if string(f.read(g, secretFile)) != "ordinary change" {
		t.Fatal("lost winning change")
	}
}

func TestQuotaAllowsOwnerReadsAndCleanup(t *testing.T) {
	t.Parallel()
	f := setup(t)
	_, err := f.admin.Upload(f.ctx, f.s, next.Edit{Name: secretFile}, strings.NewReader("existing"))
	ok(t, err)
	ok(t, f.admin.Cut(f.ctx, f.s))
	r := &deliveryBarrier{Memory: f.repo, prefix: "r-"}
	r.hit = func() { r.full = true }
	f.reconnect(f.admin, r)
	_, err = f.admin.Share(f.ctx, f.s, []next.Edit{{Name: "second", Data: []byte("change")}})
	ok(t, err)
	pin := f.admin.Pin()
	want(t, f.admin.Cut(f.ctx, f.s), next.ErrFull)
	f.reconnect(f.admin, r)
	ok(t, f.admin.Download(f.ctx, f.s, secretFile, next.ID{}, io.Discard))
	_, err = f.admin.Listing(f.ctx, f.s)
	ok(t, err)
	_, _, err = f.admin.Prune(f.ctx, 512)
	ok(t, err)
	_, err = f.admin.Maintain(f.ctx)
	ok(t, err)
	if r.deletes == 0 || f.admin.Pin() != pin {
		t.Fatal("quota blocked cleanup or changed the pin")
	}
	r.full = false
	ok(t, f.admin.Cut(f.ctx, f.s))
	if string(f.read(f.admin, "second")) != "change" {
		t.Fatal("lost pending data")
	}
}

func TestExplicitInitAfterQuota(t *testing.T) {
	t.Parallel()
	r := &deliveryBarrier{Memory: store.NewMemory(), prefix: "r-"}
	r.hit = func() { r.full = true }
	j, k := store.NewMemory(), keys(t)
	_, err := next.Init(t.Context(), r, j, k)
	want(t, err, next.ErrFull)
	r.full = false
	_, err = next.Open(t.Context(), r, j, k, next.ID{})
	want(t, err, next.ErrAbsent)
	_, err = next.Init(t.Context(), r, j, k)
	ok(t, err)
	_, err = next.Init(t.Context(), r, j, k)
	want(t, err, next.ErrConflict)
}

func TestDraftBodyAfterReceiptExpiry(t *testing.T) {
	t.Parallel()
	f := setup(t)
	b := f.newDevice()
	f.join(b, f.s, next.Writer)
	id, err := b.Upload(f.ctx, f.s, next.Edit{Name: secretFile}, strings.NewReader("first"))
	ok(t, err)
	ok(t, f.admin.Cut(f.ctx, f.s))
	original := f.status(f.admin).Files[0]
	_, err = f.admin.Upload(f.ctx, f.s, next.Edit{Name: secretFile, Expected: original.Token}, strings.NewReader("second"))
	ok(t, err)
	for range 8 {
		ok(t, f.admin.Cut(f.ctx, f.s))
	}
	f.prune(128)
	f.restart(b)
	_, err = b.Maintain(f.ctx)
	ok(t, err)
	p := b.Drafts()
	if len(p) != 1 || !p[0].Review || !p[0].Remote || p[0].Unreadable {
		t.Fatal("expected a remote-only draft", p)
	}
	err = b.RestoreDraft(f.ctx, id, secretFile, io.Discard)
	if !errors.Is(err, next.ErrDraftUnavailable) || !errors.Is(err, next.ErrAbsent) {
		t.Fatal("expected missing-body result", err)
	}
}

func TestCancelBeforeRecoveryDesignation(t *testing.T) {
	t.Parallel()
	f := setup(t)
	b, _, p := pausedWriter(t, f)
	ok(t, b.Cancel(f.ctx, p))
	checkObjects(t, f, ticketPrefix, 1)
	g := f.newDevice()
	req, err := g.Request(f.ctx, next.Scope{})
	ok(t, err)
	ok(t, f.admin.DesignateRecovery(f.ctx, req, g.Device()))
	ok(t, g.TakeOver(f.ctx, f.admin.Device()))
	for range 5 {
		f.restart(g)
		_, err = g.Maintain(f.ctx)
		ok(t, err)
	}
	checkObjects(t, f, ticketPrefix, 0)
	checkObjects(t, f, "b-", 0)
}

func TestStopDuringManualRetry(t *testing.T) {
	t.Parallel()
	f := setup(t)
	id, err := f.admin.Stage(f.ctx, f.s, write("held", ""))
	ok(t, err)
	r := &deliveryBarrier{Memory: f.repo, full: true}
	f.reconnect(f.admin, r)
	want(t, f.admin.Send(f.ctx, id), next.ErrFull)
	if f.admin.Drafts()[0].Paused {
		t.Fatal("transport failure disabled automatic retries")
	}
	r.full = false
	ctx, stop := context.WithCancel(f.ctx)
	stop()
	want(t, f.admin.Send(ctx, id), next.ErrPaused)
	f.restart(f.admin)
	m, err := f.admin.Maintain(f.ctx)
	ok(t, err)
	if m.Retried != 0 || !f.admin.Drafts()[0].Paused || len(f.status(f.admin).Files) != 0 {
		t.Fatal("retried after stop")
	}
	ok(t, f.admin.Send(f.ctx, id))
}

func TestInvalidTicketCannotBlockRecovery(t *testing.T) {
	t.Parallel()
	f := setup(t)
	b, _, p := pausedWriter(t, f)
	ok(t, b.Cancel(f.ctx, p))
	for i := range 12 {
		ok(t, f.repo.Create(f.ctx, fmt.Sprintf("%s%064x", ticketPrefix, i), []byte("invalid")))
	}
	g := f.newDevice()
	req, err := g.Request(f.ctx, next.Scope{})
	ok(t, err)
	ok(t, f.admin.DesignateRecovery(f.ctx, req, g.Device()))
	// The genuine ticket was readdressed, so its cleanup can wait for any
	// later tick, even one by the new recovery device.
	ok(t, g.TakeOver(f.ctx, f.admin.Device()))
	for range 2 {
		_, _ = g.Maintain(f.ctx)
	}
	checkObjects(t, f, ticketPrefix, 12)
	checkObjects(t, f, "b-", 0)
}

func TestConcurrentControlsFromSameDeviceStayBlocked(t *testing.T) {
	t.Parallel()
	f := setup(t)
	a := f.admin
	raw, err := a.local.Read("journal")
	ok(t, err)
	clone := store.NewMemory()
	ok(t, clone.Write("journal", raw))
	other, err := next.Open(f.ctx, f.repo, clone, a.keys, next.ID{})
	ok(t, err)
	r := &deliveryBarrier{Memory: f.repo, prefix: "r-", hit: func() {
		_, err := other.CreateEnvironment(f.ctx, "other")
		ok(t, err)
	}}
	f.reconnect(a, r)
	_, err = a.CreateEnvironment(f.ctx, "ours")
	want(t, err, next.ErrFork)
	_, err = next.Open(f.ctx, f.repo, a.local, a.keys, next.ID{})
	want(t, err, next.ErrFork)
}
