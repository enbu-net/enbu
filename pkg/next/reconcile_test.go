package next_test

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/next"
	"github.com/enbu-net/enbu/pkg/next/store"
)

const original = "first\nsecond\n"

func observed(f *team) next.Edit {
	st := f.status(f.admin)
	return next.Edit{Name: secretFile, Expected: st.Files[0].Token, Anchor: st.Anchor}
}

func siblings(t *testing.T, a, b string) (*team, next.Edit, next.ID) {
	t.Helper()
	f := setup(t)
	d := f.newDevice()
	f.join(d, f.s, next.Writer)
	_, err := d.Upload(f.ctx, f.s, next.Edit{Name: secretFile}, strings.NewReader(original))
	ok(t, err)
	ok(t, f.admin.Cut(f.ctx, f.s))
	base := observed(f)
	later, err := d.Stage(f.ctx, f.s, write("third", base.Expected))
	ok(t, err)
	second, err := f.admin.Stage(f.ctx, f.s, write(b, base.Expected))
	ok(t, err)
	_, err = f.admin.Upload(f.ctx, f.s, base, strings.NewReader(a))
	ok(t, err)
	ok(t, f.admin.Send(f.ctx, second))
	// Save the third device for a delayed delivery.
	f.admin = d
	return f, observed(f), later
}

func TestReviewedMergeAndLateThird(t *testing.T) {
	t.Parallel()
	f, e, third := siblings(t, "one\nsecond\n", "first\ntwo\n")
	c := f.admin
	result, h, err := c.Suggest(f.ctx, f.s, e)
	ok(t, err)
	if string(result) != "one\ntwo\n" {
		t.Fatal("wrong merge")
	}
	_, err = c.Accept(f.ctx, f.s, e, next.ID{1})
	want(t, err, next.ErrConflict)
	ok(t, c.Send(f.ctx, third))
	_, err = c.Accept(f.ctx, f.s, e, h)
	want(t, err, next.ErrConflict)
	if len(f.status(c).Files[0].Versions) != 3 {
		t.Fatal("late writer lost")
	}
}

func TestMergeAfterCutAndPrune(t *testing.T) {
	t.Parallel()
	f := setup(t)
	_, err := f.admin.Upload(f.ctx, f.s, next.Edit{Name: secretFile}, strings.NewReader(original))
	ok(t, err)
	e := observed(f)
	id, err := f.admin.Stage(f.ctx, f.s, write("a\nsecond\n", e.Expected))
	ok(t, err)
	_, err = f.admin.Upload(f.ctx, f.s, e, strings.NewReader("first\nb\n"))
	ok(t, err)
	ok(t, f.admin.Send(f.ctx, id))
	old := observed(f)
	ok(t, f.admin.Cut(f.ctx, f.s))
	f.prune(1)
	f.restart(f.admin)
	_, _, err = f.admin.Suggest(f.ctx, f.s, old)
	want(t, err, next.ErrLate)
	current := observed(f)
	got, h, err := f.admin.Suggest(f.ctx, f.s, current)
	ok(t, err)
	if string(got) != "a\nb\n" {
		t.Fatal("lost base")
	}
	_, err = f.admin.Accept(f.ctx, f.s, current, h)
	ok(t, err)
	ok(t, f.admin.Cut(f.ctx, f.s))
	f.prune(2)
	if !bytes.Equal(got, f.read(f.admin, secretFile)) {
		t.Fatal("different result")
	}
	chunks, err := f.repo.List(f.ctx, "b-")
	ok(t, err)
	if len(chunks) != 0 {
		t.Fatal("ancestor not retired")
	}
}

func TestManualConflictNoGuess(t *testing.T) {
	t.Parallel()
	for _, pair := range [][2]string{{"x", "y"}, {"a\x00", "b\x00"}, {"a\xff", "b\xff"}} {
		f, e, _ := siblings(t, pair[0], pair[1])
		_, _, err := f.admin.Suggest(f.ctx, f.s, e)
		want(t, err, next.ErrConflict)
		vs := f.status(f.admin).Files[0].Versions
		_, err = f.admin.Select(f.ctx, f.s, e, vs[0].ID, "backup")
		ok(t, err)
		_, err = f.admin.Select(f.ctx, f.s, e, vs[0].ID, "backup")
		want(t, err, next.ErrConflict)
		_, err = f.admin.Select(f.ctx, f.s, e, vs[1].ID, "")
		ok(t, err)
		if bytes.Equal(f.read(f.admin, secretFile), f.read(f.admin, "backup")) {
			t.Fatal("did not keep both")
		}
	}
}

func recycle(t *testing.T) *team {
	t.Helper()
	f := setup(t)
	_, err := f.admin.Upload(f.ctx, f.s, next.Edit{Name: secretFile}, strings.NewReader(original))
	ok(t, err)
	e := observed(f)
	e.Delete, e.Recycle = true, true
	_, err = f.admin.Share(f.ctx, f.s, []next.Edit{e})
	ok(t, err)
	ok(t, f.admin.Cut(f.ctx, f.s))
	f.prune(1)
	return f
}

func TestRecycleAndAudienceBoundary(t *testing.T) {
	t.Parallel()
	f := recycle(t)
	e := observed(f)
	if !f.status(f.admin).Files[0].Restorable {
		t.Fatal("no recovery")
	}
	_, err := f.admin.Select(f.ctx, f.s, e, next.ID{}, "")
	ok(t, err)
	if string(f.read(f.admin, secretFile)) != original {
		t.Fatal("restore failed")
	}
	_, err = f.admin.Select(f.ctx, f.s, e, next.ID{}, "")
	want(t, err, next.ErrConflict)
	f = recycle(t)
	d := f.newDevice()
	f.join(d, f.s, next.Writer)
	f.prune(1)
	if len(f.status(d).Files) != 0 {
		t.Fatal("new audience received deleted content")
	}
	f = recycle(t)
	for range 8 {
		ok(t, f.admin.Cut(f.ctx, f.s))
	}
	f.prune(3)
	parts, err := f.repo.List(f.ctx, "b-")
	ok(t, err)
	if len(parts) != 0 || len(f.status(f.admin).Files) != 0 {
		t.Fatal("retention not bounded")
	}
}

func TestLossOfOwnerAndFirstRecovery(t *testing.T) {
	t.Parallel()
	f := setup(t)
	a, b := f.newDevice(), f.newDevice()
	for _, d := range []*device{a, b} {
		raw, err := d.Request(f.ctx, next.Scope{})
		ok(t, err)
		ok(t, f.admin.DesignateRecovery(f.ctx, raw, d.Device()))
	}
	s, err := f.admin.NewScope(f.ctx)
	ok(t, err)
	_, err = f.admin.Share(f.ctx, s, write("survives", ""))
	ok(t, err)
	f.restart(b)
	ok(t, b.TakeOver(f.ctx, f.admin.Device()))
	if len(b.Info().Guardians) != 0 || b.Info().Owner != b.Device() {
		t.Fatal("wrong succession")
	}
	data, err := b.Read(f.ctx, s, secretFile, next.ID{})
	ok(t, err)
	if string(data) != "survives" {
		t.Fatal("lost second environment")
	}
	for _, d := range []*device{a, f.admin} {
		_, err = d.Sync(f.ctx, s)
		want(t, err, next.ErrDenied)
		want(t, d.TakeOver(f.ctx, b.Device()), next.ErrDenied)
	}
}

func TestFreshInviteAgainstOlderStore(t *testing.T) {
	t.Parallel()
	f := setup(t)
	first := f.admin.Pin()
	ok(t, f.admin.Cut(f.ctx, f.s))
	pin := f.admin.Pin()
	k, j := keys(t), store.NewMemory()
	_, err := next.OpenAt(f.ctx, f.repo, j, k, first)
	want(t, err, next.ErrLate)
	slot := fmt.Sprintf("r-%020d", pin.Number)
	raw, err := f.repo.Read(slot)
	ok(t, err)
	ok(t, f.repo.Remove(slot))
	_, err = next.OpenAt(f.ctx, f.repo, j, k, pin)
	want(t, err, next.ErrFork)
	if n, _ := j.Size(); n != 0 {
		t.Fatal("persisted stale pin")
	}
	ok(t, f.repo.Write(slot, raw))
	_, err = next.OpenAt(f.ctx, f.repo, j, k, pin)
	ok(t, err)
}
