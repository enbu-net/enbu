package next_test

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/next"
	"github.com/enbu-net/enbu/pkg/next/store"
)

// lateControl loses the client of a control PUT before the request lands.
type lateControl struct {
	*store.Memory
	abandon error
	key     string
	body    []byte
	before  func()
	denied  string
}

func (r *lateControl) Create(ctx context.Context, k string, b []byte) error {
	if strings.HasPrefix(k, "r-") {
		if err := r.abandon; err != nil {
			r.abandon, r.key, r.body = nil, k, bytes.Clone(b)
			return err
		}
		if f := r.before; f != nil {
			r.before = nil
			f()
		}
	}
	return r.Memory.Create(ctx, k, b)
}

func (r *lateControl) Get(ctx context.Context, k string) ([]byte, error) {
	if r.denied != "" && strings.HasPrefix(k, r.denied) {
		return nil, errors.New("temporarily unreadable")
	}
	return r.Memory.Get(ctx, k)
}

func (r *lateControl) land(t *testing.T) {
	t.Helper()
	ok(t, r.Memory.Create(context.WithoutCancel(t.Context()), r.key, r.body))
}

type lateRun struct {
	*team
	r        *lateControl
	guardian *device
	data     []byte
}

func rotating(t *testing.T) *lateRun {
	t.Helper()
	f := setup(t)
	r := &lateControl{Memory: f.repo}
	c, err := next.Open(f.ctx, r, f.admin.local, f.admin.keys, next.ID{})
	ok(t, err)
	f.admin.Client = c
	g := f.newDevice()
	req, err := g.Request(f.ctx, next.Scope{})
	ok(t, err)
	ok(t, f.admin.DesignateRecovery(f.ctx, req, g.Device()))
	d := f.newDevice()
	f.join(d, f.s, next.Reader)
	data := bytes.Repeat([]byte("contents"), 1<<17)
	_, err = f.admin.Share(f.ctx, f.s, []next.Edit{{Name: "big", Data: data}})
	ok(t, err)
	ok(t, f.admin.Cut(f.ctx, f.s))
	ok(t, f.admin.SetRole(f.ctx, f.s, d.Device(), next.Reader, ""))
	return &lateRun{team: f, r: r, guardian: g, data: data}
}

func (f *lateRun) edit(name string) {
	_, err := f.admin.Share(f.ctx, f.s, []next.Edit{{Name: name, Data: []byte("x")}})
	ok(f.t, err)
}

func (f *lateRun) maintain(d *device) {
	for range 12 {
		_, err := d.Maintain(f.ctx)
		ok(f.t, err)
	}
}

func (f *lateRun) intact(d *device) {
	f.t.Helper()
	if !bytes.Equal(f.read(d, "big"), f.data) {
		f.t.Fatal("live file changed")
	}
}

func TestLateRekeyKeepsLiveStreams(t *testing.T) {
	t.Parallel()
	for name, cause := range map[string]error{"stop": context.Canceled, "timeout": context.DeadlineExceeded} {
		for _, forget := range []bool{false, true} {
			t.Run(name+map[bool]string{true: " without evidence"}[forget], func(t *testing.T) {
				t.Parallel()
				f := rotating(t)
				f.r.abandon = cause
				want(t, f.admin.RekeyStep(f.ctx, f.s, 256), cause)
				ok(t, f.admin.Refresh(f.ctx))
				if next.AttemptsForTest(f.admin.Client) != 1 {
					t.Fatal("forgot an attempt still in flight")
				}
				if forget {
					next.ForgetAttemptsForTest(f.admin.Client)
				}
				f.r.land(t)
				f.edit("other")
				f.maintain(f.admin)
				f.intact(f.admin)
				if next.AttemptsForTest(f.admin.Client) != 0 || f.admin.Unfinished() && f.admin.CleanupRemaining() != 0 {
					t.Fatal("attempt never settled")
				}
			})
		}
	}
}

// The replacement of a dropped source waits while the control that names
// it can still land. Once another control has the slot it is garbage.
func TestReplacedRewriteWaitsForAttempt(t *testing.T) {
	t.Parallel()
	for _, late := range []bool{false, true} {
		f := rotating(t)
		f.r.abandon = context.Canceled
		want(t, f.admin.RekeyStep(f.ctx, f.s, 256), context.Canceled)
		token := f.status(f.admin).Files[0].Token
		_, err := f.admin.Share(f.ctx, f.s, []next.Edit{{Name: "big", Data: []byte("new"), Expected: token}})
		ok(t, err)
		f.r.abandon = context.Canceled
		first := *f.r
		want(t, f.admin.Cut(f.ctx, f.s), context.Canceled) // Drops the unfinished replacement.
		if f.admin.CleanupRemaining() == 0 {
			t.Fatal("replacement still held as work")
		}
		n, err := f.admin.SweepCancelled(f.ctx, 512)
		ok(t, err)
		if n != 0 {
			t.Fatal("deleted a stream an attempted control names")
		}
		if late {
			f.r.key, f.r.body = first.key, first.body
			f.r.land(t)
			f.intact(f.guardian) // Before the edit is seen again, storage must hold the body.
			// The late checkpoint left the edit out, so its author sends it again.
			f.maintain(f.admin)
			if string(f.read(f.admin, "big")) != "new" {
				t.Fatal("crossing edit lost")
			}
			continue
		}
		ok(t, f.admin.Cut(f.ctx, f.s))
		f.maintain(f.admin)
		if f.admin.CleanupRemaining() != 0 || string(f.read(f.admin, "big")) != "new" {
			t.Fatal("garbage retained")
		}
	}
}

func TestLateRekeyThenHandover(t *testing.T) {
	t.Parallel()
	f := rotating(t)
	f.r.abandon = context.Canceled
	want(t, f.admin.RekeyStep(f.ctx, f.s, 256), context.Canceled)
	f.r.land(t)
	ok(t, f.guardian.TakeOver(f.ctx, f.admin.Device()))
	f.maintain(f.admin)
	f.maintain(f.guardian)
	f.intact(f.guardian)
}

// A former owner surrenders unpublished replacements. The new owner checks
// that they are unused, then reclaims the storage.
func TestFormerOwnerSurrendersRewrites(t *testing.T) {
	t.Parallel()
	f := rotating(t)
	f.r.abandon = context.Canceled
	want(t, f.admin.RekeyStep(f.ctx, f.s, 256), context.Canceled)
	ok(t, f.guardian.TakeOver(f.ctx, f.admin.Device()))
	f.maintain(f.admin)
	if f.admin.CleanupRemaining() != 0 {
		t.Fatal("former owner kept unfinished work")
	}
	f.maintain(f.guardian)
	f.intact(f.guardian)
	names, err := f.repo.List(f.ctx, "b-")
	ok(t, err)
	if len(names) != 1 {
		t.Fatal("orphaned replacement retained", names)
	}
}

func TestLateControlDoesNotLockOwner(t *testing.T) {
	t.Parallel()
	f := rotating(t)
	f.r.abandon = context.Canceled
	want(t, f.admin.RekeyStep(f.ctx, f.s, 256), context.Canceled)
	f.edit("other")
	f.r.before = func() { f.r.land(t) }
	want(t, f.admin.Cut(f.ctx, f.s), next.ErrConflict)
	c, err := next.Open(f.ctx, f.r, f.admin.local, f.admin.keys, next.ID{})
	ok(t, err)
	f.admin.Client = c
	ok(t, f.admin.Cut(f.ctx, f.s))
	f.maintain(f.admin)
	f.intact(f.admin)
}

// Only a control this device remembers is a late attempt. Any other record
// signed with the same key is still a fork.
func TestUnknownOwnControlIsAFork(t *testing.T) {
	t.Parallel()
	f := rotating(t)
	f.r.abandon = context.Canceled
	want(t, f.admin.Cut(f.ctx, f.s), context.Canceled)
	next.ForgetAttemptsForTest(f.admin.Client)
	f.r.before = func() { f.r.land(t) }
	want(t, f.admin.Cut(f.ctx, f.s), next.ErrFork)
}

func TestUnverifiedRewriteIsHeldWithoutBlockingCleanup(t *testing.T) {
	t.Parallel()
	f := rotating(t)
	f.r.abandon = context.Canceled
	want(t, f.admin.RekeyStep(f.ctx, f.s, 256), context.Canceled)
	token := f.status(f.admin).Files[0].Token
	_, err := f.admin.Share(f.ctx, f.s, []next.Edit{{Name: "big", Data: []byte("new"), Expected: token}})
	ok(t, err)
	ok(t, f.admin.Cut(f.ctx, f.s))
	// Queue an unrelated cancelled upload behind the held replacement.
	_, err = f.admin.Upload(f.ctx, f.s, next.Edit{Name: "draft"}, &brokenTail{left: next.ChunkSize})
	if err == nil {
		t.Fatal("upload finished")
	}
	p, _ := f.admin.Progress()
	f.r.denied = "s-"
	if err = f.admin.Cancel(f.ctx, p); err != nil {
		t.Fatal(err)
	}
	if n := f.admin.CleanupRemaining(); n != 2 {
		t.Fatal("held", n)
	}
	f.r.denied = ""
	f.maintain(f.admin)
	if f.admin.CleanupRemaining() != 0 {
		t.Fatal("cleanup never resumed")
	}
}

type brokenTail struct{ left int }

func (b *brokenTail) Read(p []byte) (int, error) {
	if b.left == 0 {
		return 0, errors.New("source unavailable")
	}
	n := min(len(p), b.left)
	b.left -= n
	return n, nil
}

// A failed journal write keeps the attempt, so a retry settles it again.
func TestLateControlSurvivesFailedJournalWrite(t *testing.T) {
	t.Parallel()
	f := rotating(t)
	j := &brokenJournal{Memory: f.admin.local}
	c, err := next.Open(f.ctx, f.r, j, f.admin.keys, next.ID{})
	ok(t, err)
	f.admin.Client = c
	f.r.abandon = context.Canceled
	want(t, f.admin.RekeyStep(f.ctx, f.s, 256), context.Canceled)
	f.r.land(t)
	j.fail = true
	if err = f.admin.Refresh(f.ctx); err == nil || next.AttemptsForTest(f.admin.Client) != 1 {
		t.Fatal("changed state without saving it", err)
	}
	j.fail = false
	f.edit("other")
	f.maintain(f.admin)
	f.intact(f.admin)
}

type brokenJournal struct {
	*store.Memory
	fail bool
}

func (j *brokenJournal) Write(k string, b []byte) error {
	if j.fail {
		return errors.New("disk unavailable")
	}
	return j.Memory.Write(k, b)
}
