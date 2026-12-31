package next_test

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/next"
)

const ticketPrefix = "e-cancel-"

type restrictedWriter struct {
	*interrupted
	deletes   int
	loseReply bool
}

func (r *restrictedWriter) Delete(context.Context, string) error {
	r.deletes++
	return next.ErrDenied
}

func (r *restrictedWriter) Create(ctx context.Context, k string, b []byte) error {
	if err := r.interrupted.Create(ctx, k, b); err != nil {
		return err
	}
	if r.loseReply && strings.HasPrefix(k, ticketPrefix) {
		r.loseReply = false
		return errOffline
	}
	return nil
}

func pausedWriter(t *testing.T, f *team) (*device, *restrictedWriter, next.Progress) {
	t.Helper()
	b := f.newDevice()
	f.join(b, f.s, next.Writer)
	r := &restrictedWriter{interrupted: &interrupted{Memory: f.repo}}
	c, err := next.Open(f.ctx, r, b.local, b.keys, next.ID{})
	ok(t, err)
	b.Client = c
	_, err = b.Upload(f.ctx, f.s, next.Edit{Name: secretFile}, bytes.NewReader(make([]byte, next.ChunkSize+1)))
	want(t, err, errOffline)
	p, found := b.Progress()
	if !found || p.Confirmed != next.ChunkSize {
		t.Fatal("no resumable intent")
	}
	return b, r, p
}

func checkObjects(t *testing.T, f *team, prefix string, n int) []string {
	t.Helper()
	names, err := f.repo.List(f.ctx, prefix)
	ok(t, err)
	if len(names) != n {
		t.Fatalf("expected %d objects under %s, got %d", n, prefix, len(names))
	}
	return names
}

func TestDelegatedCancellation(t *testing.T) {
	t.Parallel()
	f := setup(t)
	b, r, p := pausedWriter(t, f)
	ok(t, b.Cancel(f.ctx, p))
	if r.deletes != 0 || b.CleanupRemaining() != 0 {
		t.Fatal("writer still needs delete privileges")
	}
	checkObjects(t, f, "b-", 2)
	name := checkObjects(t, f, ticketPrefix, 1)[0]
	raw, err := f.repo.Read(name)
	ok(t, err)
	if bytes.Contains(raw, []byte(secretFile)) {
		t.Fatal("plaintext filename")
	}
	// The writer is removed and never opens this journal again.
	ok(t, f.admin.SetRole(f.ctx, f.s, b.Device(), next.Writer, ""))
	_, err = f.admin.Maintain(f.ctx)
	ok(t, err)
	checkObjects(t, f, "b-", 0)
	checkObjects(t, f, ticketPrefix, 0)
}

func TestDelegatedRestartAndLostReply(t *testing.T) {
	t.Parallel()
	f := setup(t)
	b, r, p := pausedWriter(t, f)
	r.loseReply = true
	want(t, b.Cancel(f.ctx, p), errOffline)
	f.restart(b)
	if _, found := b.Progress(); found || b.CleanupRemaining() != 2 {
		t.Fatal("cancellation not durable")
	}
	_, err := b.Maintain(f.ctx)
	ok(t, err)
	checkObjects(t, f, ticketPrefix, 1)
	for i := range 3 {
		f.restart(f.admin)
		n, more, err := f.admin.SweepDelegated(f.ctx, 1)
		ok(t, err)
		if n != 1 || more != (i < 2) {
			t.Fatal("wrong remaining work or budget")
		}
		checkObjects(t, f, "b-", max(1-i, 0))
	}
	checkObjects(t, f, ticketPrefix, 0)
}

func TestDelegatedRejectsPublishedAndUndo(t *testing.T) {
	t.Parallel()
	f := setup(t)
	b, _, p := pausedWriter(t, f)
	name, raw, err := b.CaptureCancellation(p.ID, 2)
	ok(t, err)
	data := make([]byte, next.ChunkSize+1)
	_, err = b.Upload(f.ctx, f.s, next.Edit{Name: secretFile}, bytes.NewReader(data))
	ok(t, err)
	want(t, b.Cancel(f.ctx, p), next.ErrConflict)
	ok(t, f.repo.Create(f.ctx, name, raw))
	for i := range 3 {
		_, _, err = f.admin.SweepDelegated(f.ctx, 32)
		want(t, err, next.ErrConflict)
		checkObjects(t, f, "b-", 2)
		if i == 1 {
			e := observed(f)
			e.Delete, e.Recycle = true, true
			_, err = f.admin.Share(f.ctx, f.s, []next.Edit{e})
			ok(t, err)
		}
		ok(t, f.admin.Cut(f.ctx, f.s))
	}
	_, err = f.admin.Select(f.ctx, f.s, observed(f), next.ID{}, "")
	ok(t, err)
	if !bytes.Equal(f.read(f.admin, secretFile), data) {
		t.Fatal("undo stream damaged")
	}
}

func TestDelegatedRejectsFalseTarget(t *testing.T) {
	t.Parallel()
	f := setup(t)
	b, _, p := pausedWriter(t, f)
	victim := p.ID
	victim[0] ^= 1
	name, raw, err := b.CaptureCancellation(victim, 2)
	ok(t, err)
	ok(t, f.repo.Create(f.ctx, name, raw))
	n, _, err := f.admin.SweepDelegated(f.ctx, 32)
	want(t, err, next.ErrDenied)
	if n != 0 {
		t.Fatal("invalid ticket acted on")
	}
	checkObjects(t, f, "b-", 2)
	checkObjects(t, f, ticketPrefix, 1)
	// Bad tickets remain untrusted, but cannot starve a real cancellation.
	for i := range 17 {
		ok(t, f.repo.Create(f.ctx, fmt.Sprintf("%s%064x", ticketPrefix, i), raw))
	}
	ok(t, b.Cancel(f.ctx, p))
	for range 4 {
		f.restart(f.admin)
		_, _, _ = f.admin.SweepDelegated(f.ctx, 32)
	}
	checkObjects(t, f, "b-", 0)
	checkObjects(t, f, ticketPrefix, 18)
}

func TestDelegatedTakeoverAndInterruptedDelete(t *testing.T) {
	t.Parallel()
	f := setup(t)
	g := f.newDevice()
	raw, err := g.Request(f.ctx, next.Scope{})
	ok(t, err)
	ok(t, f.admin.DesignateRecovery(f.ctx, raw, g.Device()))
	b, _, p := pausedWriter(t, f)
	ok(t, b.Cancel(f.ctx, p))
	// The original administrator loses a DELETE reply and is then lost.
	r := &lossOnDelete{interrupted: &interrupted{Memory: f.repo}, fail: true}
	c, err := next.Open(f.ctx, r, f.admin.local, f.admin.keys, next.ID{})
	ok(t, err)
	_, _, err = c.SweepDelegated(f.ctx, 32)
	want(t, err, errOffline)
	checkObjects(t, f, "b-", 1)
	checkObjects(t, f, ticketPrefix, 1)
	_, _, err = g.SweepDelegated(f.ctx, 32)
	want(t, err, next.ErrDenied)
	ok(t, g.TakeOver(f.ctx, f.admin.Device()))
	_, err = g.Maintain(f.ctx)
	ok(t, err)
	checkObjects(t, f, "b-", 0)
	checkObjects(t, f, ticketPrefix, 0)
}

func TestDelegatedFairness(t *testing.T) {
	t.Parallel()
	f := setup(t)
	for range 2 {
		b, _, p := pausedWriter(t, f)
		ok(t, b.Cancel(f.ctx, p))
	}
	checkObjects(t, f, "b-", 4)
	for i := range 6 {
		f.restart(f.admin)
		n, more, err := f.admin.SweepDelegated(f.ctx, 1)
		ok(t, err)
		if n != 1 || more != (i < 5) {
			t.Fatal("wrong sweep budget")
		}
		if i == 1 {
			for _, key := range checkObjects(t, f, "b-", 2) {
				if !strings.HasSuffix(key, "-0000000000000000") {
					t.Fatal("an upload was starved")
				}
			}
		}
	}
	checkObjects(t, f, "b-", 0)
	checkObjects(t, f, ticketPrefix, 0)
}

type cappedQueue struct{ next.Remote }

func (r *cappedQueue) List(ctx context.Context, prefix string) ([]string, error) {
	if prefix == ticketPrefix {
		return nil, next.ErrLimit
	}
	return r.Remote.List(ctx, prefix)
}

func TestDelegatedPartialListingAndMissingEvidence(t *testing.T) {
	t.Parallel()
	f := setup(t)
	b, _, p := pausedWriter(t, f)
	c, err := next.Open(f.ctx, &cappedQueue{Remote: f.repo}, f.admin.local, f.admin.keys, next.ID{})
	ok(t, err)
	for _, count := range []uint64{0, ^uint64(0)} {
		name, bad, e := b.CaptureCancellation(p.ID, count)
		ok(t, e)
		ok(t, f.repo.Create(f.ctx, name, bad))
		_, _, e = c.SweepDelegated(f.ctx, 32)
		want(t, e, next.ErrInvalid)
		checkObjects(t, f, "b-", 2)
		ok(t, f.repo.Remove(name))
	}
	// A valid signature and long range without its first part are
	// insufficient. Keep the receipt for investigation and retry.
	name, raw, err := b.CaptureCancellation(p.ID, 600)
	ok(t, err)
	ok(t, f.repo.Create(f.ctx, name, raw))
	for _, key := range checkObjects(t, f, "b-", 2) {
		if strings.HasSuffix(key, "-0000000000000000") {
			ok(t, f.repo.Remove(key))
		}
	}
	n, _, err := c.SweepDelegated(f.ctx, 32)
	want(t, err, next.ErrIncomplete)
	if n != 0 {
		t.Fatal("missing evidence allowed deletion")
	}
	checkObjects(t, f, "b-", 1)
	checkObjects(t, f, ticketPrefix, 1)
}
