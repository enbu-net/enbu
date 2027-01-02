package next_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/next"
	"github.com/enbu-net/enbu/pkg/next/store"
)

func TestSendInterruptedRefresh(t *testing.T) {
	t.Parallel()
	for _, stopped := range []bool{false, true} {
		f := setup(t)
		id, err := f.admin.Stage(f.ctx, f.s, write("one", ""))
		ok(t, err)
		r := &deliveryBarrier{Memory: f.repo, prefix: "r-"}
		f.reconnect(f.admin, r)
		r.unreadable = true
		ctx, stop := context.WithCancel(f.ctx)
		if stopped {
			stop()
		}
		err = f.admin.Send(ctx, id)
		stop()
		if stopped {
			want(t, err, next.ErrPaused)
		} else {
			want(t, err, errOffline)
		}
		f.restart(f.admin)
		m, err := f.admin.Maintain(f.ctx)
		ok(t, err)
		if stopped {
			if m.Retried != 0 || len(f.status(f.admin).Files) != 0 || !f.admin.Drafts()[0].Paused {
				t.Fatal("stopped request was scheduled again")
			}
		} else if m.Retried != 1 || string(f.read(f.admin, secretFile)) != "one" {
			t.Fatal("transport failure before first write disabled automatic retry")
		}
	}
}

type failedLocalCommit struct {
	*store.Memory
	prefix string
	after  bool
}

func (j *failedLocalCommit) Write(key string, data []byte) error {
	if !strings.HasPrefix(key, j.prefix) {
		return j.Memory.Write(key, data)
	}
	if j.after {
		if err := j.Memory.Write(key, data); err != nil {
			return err
		}
	}
	return next.ErrFull
}

func TestQuotaStageLeavesOnlyCommittedDrafts(t *testing.T) {
	t.Parallel()
	for _, k := range []string{"journal", "b-"} {
		for _, after := range []bool{false, true} {
			f := setup(t)
			j := &failedLocalCommit{Memory: f.admin.local, prefix: k, after: after}
			c, err := next.Open(f.ctx, f.repo, j, f.admin.keys, next.ID{})
			ok(t, err)
			payload := bytes.Repeat([]byte("abc"), 65536)
			_, err = c.Stage(f.ctx, f.s, []next.Edit{{Name: secretFile, Data: payload}})
			want(t, err, next.ErrFull)
			if k == "journal" && after && len(c.Drafts()) != 1 {
				t.Error("accepted draft invisible until restart")
			}
			f.restart(f.admin)
			names, err := j.List(f.ctx, "b-")
			ok(t, err)
			drafts := f.admin.Drafts()
			if k == "journal" && after {
				if len(drafts) != 1 || len(names) != 1 {
					t.Fatal("lost accepted local draft", drafts, names)
				}
				restored, err := f.admin.Recover(drafts[0].ID, secretFile)
				ok(t, err)
				if !bytes.Equal(restored, payload) {
					t.Fatal("draft changed after uncertain commit")
				}
			} else if len(drafts) > 0 || len(names) > 0 {
				t.Errorf("failed %s write after=%v left %d untracked parts and %d drafts", k, after, len(names), len(drafts))
			}
		}
	}
}

func TestFormerOwnerCancellation(t *testing.T) {
	t.Parallel()
	f := setup(t)
	g := reviewGuardian(t, f)
	r := &lossOnDelete{interrupted: &interrupted{Memory: f.repo}, fail: true}
	f.reconnect(f.admin, r)
	_, err := f.admin.Upload(f.ctx, f.s, next.Edit{Name: secretFile}, bytes.NewReader(make([]byte, next.ChunkSize+1)))
	want(t, err, errOffline)
	p, exists := f.admin.Progress()
	if !exists {
		t.Fatal("missing interrupted owner transfer")
	}
	want(t, f.admin.Cancel(f.ctx, p), errOffline)
	checkObjects(t, f, "b-", 1)
	ok(t, g.TakeOver(f.ctx, f.admin.Device()))
	former := &restrictedWriter{interrupted: &interrupted{Memory: f.repo}}
	f.reconnect(f.admin, former)
	_, err = f.admin.Maintain(f.ctx)
	ok(t, err)
	if former.deletes != 0 || f.admin.CleanupRemaining() != 0 {
		t.Fatal("former owner attempted a privileged delete")
	}
	_, err = g.Maintain(f.ctx)
	ok(t, err)
	checkObjects(t, f, "b-", 0)
	checkObjects(t, f, ticketPrefix, 0)
}

func TestCancelledTicketReplayAfterCleanup(t *testing.T) {
	t.Parallel()
	f := setup(t)
	g := reviewGuardian(t, f)
	b, _, p := pausedWriter(t, f)
	// Two parts still exist from an extent that has already been partially
	// erased. A writer missing the acknowledgement may deliver it twice.
	name, data, err := b.CaptureCancellation(p.ID, next.AutoDeletes+1)
	ok(t, err)
	ok(t, f.repo.Create(f.ctx, name, data))
	for range 2 {
		_, _, err = f.admin.SweepDelegated(f.ctx, next.AutoDeletes)
		ok(t, err)
	}
	checkObjects(t, f, "b-", 0)
	checkObjects(t, f, ticketPrefix, 0)
	ok(t, f.repo.Create(f.ctx, name, data))
	ok(t, g.TakeOver(f.ctx, f.admin.Device()))
	f.restart(g)
	n, more, err := g.SweepDelegated(f.ctx, next.AutoDeletes)
	ok(t, err)
	if more || n != 1 {
		t.Fatal("only the duplicate receipt should be removed", n, more)
	}
	checkObjects(t, f, ticketPrefix, 0)
}

func TestCancellationConcurrentHandover(t *testing.T) {
	t.Parallel()
	f := setup(t)
	writer, _, p := pausedWriter(t, f)
	var owner *device
	r := &deliveryBarrier{Memory: f.repo, prefix: ticketPrefix}
	f.reconnect(writer, r)
	r.hit = func() {
		owner = reviewGuardian(t, f)
		ok(t, owner.TakeOver(f.ctx, f.admin.Device()))
	}
	err := writer.Cancel(f.ctx, p)
	if err != nil && !errors.Is(err, next.ErrLate) {
		t.Fatal(err)
	}
	f.restart(writer)
	_, err = writer.Maintain(f.ctx)
	ok(t, err)
	for range 3 {
		_, err = owner.Maintain(f.ctx)
		ok(t, err)
	}
	checkObjects(t, f, "b-", 0)
	// A former recipient's undecipherable envelope is not authority
	// for the new owner to issue an arbitrary metadata delete.
	checkObjects(t, f, ticketPrefix, 1)
	if writer.CleanupRemaining() != 0 {
		t.Fatal("writer failed to reach current authority")
	}
}

// Simulate S3 applying part of a bulk DELETE and losing its response.
// A new owner has no access to its predecessor's private erase cursor.
type partialBatch struct {
	*store.Memory
	batches int
}

func (r *partialBatch) DeleteParts(ctx context.Context, names []string) error {
	r.batches++
	if r.batches == 2 {
		if err := r.Delete(ctx, names[len(names)-1]); err != nil {
			return err
		}
		return errOffline
	}
	for _, k := range names {
		if err := r.Delete(ctx, k); err != nil {
			return err
		}
	}
	return nil
}

func TestLostBatchCancellationHandover(t *testing.T) {
	t.Parallel()
	f := setup(t)
	g := reviewGuardian(t, f)
	b, _, p := pausedWriter(t, f)
	name, data, err := b.CaptureCancellation(p.ID, next.AutoDeletes+3)
	ok(t, err)
	ok(t, f.repo.Create(f.ctx, name, data))
	// The claimed extent is honest: its last confirmed part exists.
	base := checkObjects(t, f, "b-", 2)[0][:len("b-")+32+1+64]
	ok(t, f.repo.Create(f.ctx, fmt.Sprintf("%s-%016x", base, next.AutoDeletes+1), []byte("part")))
	r := &partialBatch{Memory: f.repo}
	f.reconnect(f.admin, r)
	_, _, err = f.admin.SweepDelegated(f.ctx, next.AutoDeletes)
	ok(t, err)
	_, _, err = f.admin.SweepDelegated(f.ctx, next.AutoDeletes)
	want(t, err, errOffline)
	ok(t, g.TakeOver(f.ctx, f.admin.Device()))
	for range 4 {
		_, _, err = g.SweepDelegated(f.ctx, next.AutoDeletes)
		ok(t, err)
	}
	checkObjects(t, f, "b-", 0)
	checkObjects(t, f, ticketPrefix, 0)
}

func TestDraftDestinationRequired(t *testing.T) {
	t.Parallel()
	f := setup(t)
	id, err := f.admin.Stage(f.ctx, f.s, write("draft", ""))
	ok(t, err)
	want(t, f.admin.RestoreDraft(f.ctx, id, secretFile, nil), next.ErrInvalid)
	var out bytes.Buffer
	ok(t, f.admin.RestoreDraft(f.ctx, id, secretFile, &out))
	if out.String() != "draft" {
		t.Fatal("unreadable draft after destination error")
	}
}

type unavailableParts struct{ next.Remote }

func (r unavailableParts) List(ctx context.Context, prefix string) ([]string, error) {
	if strings.HasPrefix(prefix, "b-") {
		return nil, errOffline
	}
	return r.Remote.List(ctx, prefix)
}

func TestCancelledTicketNeedsFullListing(t *testing.T) {
	t.Parallel()
	f := setup(t)
	b, _, p := pausedWriter(t, f)
	name, data, err := b.CaptureCancellation(p.ID, next.AutoDeletes+1)
	ok(t, err)
	ok(t, f.repo.Create(f.ctx, name, data))
	for _, k := range checkObjects(t, f, "b-", 2) {
		ok(t, f.repo.Remove(k))
	}
	f.reconnect(f.admin, unavailableParts{Remote: f.repo})
	n, more, err := f.admin.SweepDelegated(f.ctx, next.AutoDeletes+2)
	want(t, err, errOffline)
	want(t, err, next.ErrIncomplete)
	if n != 0 || !more {
		t.Fatal("incomplete listing authorized deletion")
	}
	checkObjects(t, f, ticketPrefix, 1)
}

func TestRetryStaysBoundAfterLostRefresh(t *testing.T) {
	t.Parallel()
	f := setup(t)
	id, err := f.admin.Stage(f.ctx, f.s, write("draft", ""))
	ok(t, err)
	r := &deliveryBarrier{Memory: f.repo, prefix: "r-"}
	f.reconnect(f.admin, r)
	r.unreadable = true
	want(t, f.admin.Send(f.ctx, id), errOffline)
	f.restart(f.admin)
	peer := f.newDevice()
	f.join(peer, f.s, next.Reader)
	m, err := f.admin.Maintain(f.ctx)
	ok(t, err)
	if m.Retried != 0 || len(f.status(peer).Files) != 0 {
		t.Fatal("retry crossed a recipient change")
	}
	drafts := f.admin.Drafts()
	if len(drafts) != 1 || !drafts[0].Review {
		t.Fatal("expected a reviewable draft")
	}
}

func TestCancellationDuringGuardianPublication(t *testing.T) {
	t.Parallel()
	f := setup(t)
	b, _, p := pausedWriter(t, f)
	r := &deliveryBarrier{Memory: f.repo, prefix: "r-", hit: func() {
		// Delivery and its author-side readback both occur after the
		// preliminary drain, before the new control becomes visible.
		ok(t, b.Cancel(f.ctx, p))
		checkObjects(t, f, ticketPrefix, 1)
	}}
	f.reconnect(f.admin, r)
	g := reviewGuardian(t, f)
	ok(t, g.TakeOver(f.ctx, f.admin.Device()))
	_, err := g.Maintain(f.ctx)
	ok(t, err)
	checkObjects(t, f, "b-", 0)
	checkObjects(t, f, ticketPrefix, 0)
}
