package next_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/enbu-net/enbu/pkg/clock"
	"github.com/enbu-net/enbu/pkg/next"
	"github.com/enbu-net/enbu/pkg/next/store"
)

func TestTakeoverReviewBoundToGuardian(t *testing.T) {
	t.Parallel()
	f := setup(t)
	first, second := reviewGuardian(t, f), reviewGuardian(t, f)
	me := f.admin.Device()
	_, err := f.admin.Upload(f.ctx, f.s, next.Edit{Name: secretFile}, strings.NewReader("pending"))
	ok(t, err)
	r := &authorityRemote{Memory: f.repo}
	attachAuthorityRemote(t, f, first, r)
	attachAuthorityRemote(t, f, second, r)
	a := pendingReview(t, first.TakeOver(f.ctx, me), 1)
	b := pendingReview(t, second.TakeOver(f.ctx, me), 1)
	want(t, second.TakeOverReviewed(f.ctx, me, a.Review), next.ErrConflict)
	ok(t, second.TakeOverReviewed(f.ctx, me, b.Review))
	_, err = first.Sync(f.ctx, f.s)
	want(t, err, next.ErrDenied)
}

func TestSingleRemovalWarningAfterLostReply(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"normal", "emergency"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			f := setup(t)
			empty, err := f.admin.NewScope(f.ctx)
			ok(t, err)
			reader := f.newDevice()
			f.join(reader, f.s, next.Reader)
			_, err = f.admin.Upload(f.ctx, f.s, next.Edit{Name: secretFile}, strings.NewReader("existing"))
			ok(t, err)
			ok(t, f.admin.Cut(f.ctx, f.s))
			a := f.status(f.admin).Anchor
			f.reconnect(f.admin, &lostReply{Memory: f.repo, prefix: "r-"})
			if mode == "normal" {
				err = f.admin.SetRoleAt(f.ctx, f.s, a, reader.Device(), next.Reader, "")
			} else {
				err = f.admin.EmergencyRemove(f.ctx, f.s, a, reader.Device(), next.Reader)
			}
			want(t, err, errOffline)
			f.restart(f.admin)
			_, err = f.admin.Listing(f.ctx, empty)
			ok(t, err)
			if !f.admin.Unfinished() {
				t.Fatal("lost rekey warning after a missing control response")
			}
			_, err = reader.Sync(f.ctx, f.s)
			want(t, err, next.ErrDenied)
			for range 3 {
				_, err = f.admin.Maintain(f.ctx)
				ok(t, err)
			}
			if f.admin.Unfinished() {
				t.Fatal("rekey warning stayed active after completion")
			}
		})
	}
}

type failedStage struct{ *store.Memory }

func (r *failedStage) Create(ctx context.Context, k string, b []byte) error {
	if strings.HasPrefix(k, "s-") {
		return next.ErrFull
	}
	return r.Memory.Create(ctx, k, b)
}

func TestSingleAuthorityStageCleanup(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"admit", "promote", "remove", "urgent", "environment"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			f := setup(t)
			d := f.newDevice()
			req, err := d.Request(f.ctx, f.s)
			ok(t, err)
			if mode != "admit" {
				f.join(d, f.s, next.Reader)
			}
			f.prune(512)
			a := f.status(f.admin).Anchor
			before, err := f.repo.List(f.ctx, "")
			ok(t, err)
			f.reconnect(f.admin, &failedStage{Memory: f.repo})
			switch mode {
			case "environment":
				_, err = f.admin.CreateEnvironment(f.ctx, "other")
			case "admit":
				err = f.admin.Admit(f.ctx, f.s, req, d.Device(), next.Reader)
			case "promote":
				err = f.admin.SetRoleAt(f.ctx, f.s, a, d.Device(), next.Reader, next.Writer)
			case "remove":
				err = f.admin.SetRoleAt(f.ctx, f.s, a, d.Device(), next.Reader, "")
			case "urgent":
				err = f.admin.EmergencyRemove(f.ctx, f.s, a, d.Device(), next.Reader)
			}
			want(t, err, next.ErrFull)
			f.restart(f.admin)
			_, err = f.admin.Maintain(f.ctx)
			ok(t, err)
			after, err := f.repo.List(f.ctx, "")
			ok(t, err)
			slices.Sort(before)
			slices.Sort(after)
			if !slices.Equal(before, after) || f.status(f.admin).Anchor != a {
				t.Fatalf("failed %s left metadata or changed the authority: before=%d after=%d", mode, len(before), len(after))
			}
		})
	}
}

func TestRetireInterruptedRekeyAfterTakeover(t *testing.T) {
	t.Parallel()
	f := setup(t)
	g := reviewGuardian(t, f)
	r := f.newDevice()
	f.join(r, f.s, next.Reader)
	data := strings.Repeat("b", next.ChunkSize+1)
	_, err := f.admin.Upload(f.ctx, f.s, next.Edit{Name: secretFile}, strings.NewReader(data))
	ok(t, err)
	ok(t, f.admin.SetRole(f.ctx, f.s, r.Device(), next.Reader, ""))
	ok(t, f.admin.RekeyStep(f.ctx, f.s, 1))
	old := f.admin
	ok(t, g.TakeOver(f.ctx, old.Device()))
	f.admin = g
	f.restart(old)
	_, err = old.Maintain(f.ctx)
	ok(t, err)
	_, err = g.Maintain(f.ctx)
	ok(t, err)
	f.prune(512)
	parts, err := f.repo.List(f.ctx, "b-")
	ok(t, err)
	if string(f.read(g, secretFile)) != data || len(parts) != 2 || old.Unfinished() {
		t.Fatalf("partial rekey leaked after transfer: parts=%d unfinished=%t", len(parts), old.Unfinished())
	}
}

// The control did reach storage. A successor may have retained the
// re-encrypted bytes even when the former owner has not read its reply.
func TestPublishedRekeyAfterTakeover(t *testing.T) {
	t.Parallel()
	f := setup(t)
	g := reviewGuardian(t, f)
	d := f.newDevice()
	f.join(d, f.s, next.Reader)
	_, err := f.admin.Upload(f.ctx, f.s, next.Edit{Name: secretFile}, strings.NewReader("published"))
	ok(t, err)
	ok(t, f.admin.SetRole(f.ctx, f.s, d.Device(), next.Reader, ""))
	old := f.admin
	f.reconnect(old, &lostReply{Memory: f.repo, prefix: "r-"})
	want(t, old.RekeyStep(f.ctx, f.s, 1), errOffline)
	ok(t, g.TakeOver(f.ctx, old.Device()))
	f.admin = g
	f.restart(old)
	_, err = old.Maintain(f.ctx)
	ok(t, err)
	f.prune(512)
	if old.Unfinished() || string(f.read(g, secretFile)) != "published" {
		t.Fatal("lost a published destination after a takeover")
	}
}

func TestInterruptedRekeySupersededDuringDowngrade(t *testing.T) {
	t.Parallel()
	f := setup(t)
	w, r := f.newDevice(), f.newDevice()
	f.join(w, f.s, next.Writer)
	f.join(r, f.s, next.Reader)
	_, err := f.admin.Upload(f.ctx, f.s, next.Edit{Name: secretFile}, strings.NewReader(strings.Repeat("z", next.ChunkSize+1)))
	ok(t, err)
	ok(t, f.admin.SetRole(f.ctx, f.s, r.Device(), next.Reader, ""))
	ok(t, f.admin.RekeyStep(f.ctx, f.s, 1))
	st := f.status(w)
	_, err = w.Share(f.ctx, f.s, write("replacement", st.Files[0].Token))
	ok(t, err)
	ok(t, f.admin.SetRoleAt(f.ctx, f.s, st.Anchor, w.Device(), next.Writer, next.Reader))
	f.restart(f.admin)
	_, err = f.admin.Maintain(f.ctx)
	ok(t, err)
	f.prune(512)
	parts, err := f.repo.List(f.ctx, "b-")
	ok(t, err)
	if string(f.read(w, secretFile)) != "replacement" || len(parts) != 0 || f.admin.Unfinished() {
		t.Fatalf("obsolete rekey survived downgrade: parts=%d unfinished=%t", len(parts), f.admin.Unfinished())
	}
}

func TestAdmissionAfterCompactionAndTakeover(t *testing.T) {
	t.Parallel()
	f := setup(t)
	other, err := f.admin.NewScope(f.ctx)
	ok(t, err)
	g := reviewGuardian(t, f)
	for f.admin.Pin().Number < 64 {
		ok(t, f.admin.Cut(f.ctx, f.s))
	}
	invite := f.admin.Pin().ForAdmission()
	d := f.newDevice()
	req, err := d.Request(f.ctx, other)
	ok(t, err)
	for f.admin.Pin().Number < 128 {
		ok(t, f.admin.Cut(f.ctx, other))
	}
	f.prune(512)
	f.restart(d)
	_, err = next.OpenAt(f.ctx, f.repo, d.local, d.keys, invite)
	ok(t, err)
	ok(t, g.TakeOver(f.ctx, f.admin.Device()))
	f.admin = g
	f.restart(d)
	_, err = next.OpenAt(f.ctx, f.repo, d.local, d.keys, invite)
	want(t, err, next.ErrLate)
	_, err = next.OpenAt(f.ctx, f.repo, store.NewMemory(), keys(t), invite)
	want(t, err, next.ErrLate)
	want(t, g.Admit(f.ctx, other, req, d.Device(), next.Writer), next.ErrLate)
	req, err = d.Request(f.ctx, other)
	ok(t, err)
	ok(t, g.Admit(f.ctx, other, req, d.Device(), next.Reader))
	st, err := d.Describe(f.ctx, other)
	ok(t, err)
	if st.Members[d.Device()] != next.Reader {
		t.Fatal("new invitation did not take effect")
	}
}

type slowEnvironments struct {
	*store.Memory
	now    *clock.Fake
	bodies int
}

func (r *slowEnvironments) Get(ctx context.Context, k string) ([]byte, error) {
	if strings.HasPrefix(k, "b-") {
		r.bodies++
		r.now.Advance(6 * time.Second)
		if until, ok := ctx.Deadline(); ok && !r.now.Now().Before(until) {
			return nil, context.DeadlineExceeded
		}
	}
	return r.Memory.Get(ctx, k)
}

func TestRecoverySharesVerificationDeadline(t *testing.T) {
	t.Parallel()
	f := setup(t)
	_, err := f.admin.NewScope(f.ctx)
	ok(t, err)
	g := reviewGuardian(t, f)
	for _, s := range f.admin.Info().Scopes {
		_, err = f.admin.Upload(f.ctx, s, next.Edit{Name: secretFile}, strings.NewReader("slow"))
		ok(t, err)
	}
	remote := &slowEnvironments{Memory: f.repo, now: clock.NewFake()}
	f.reconnect(g, remote)
	next.UseClockForTest(g.Client, remote.now)
	owner := f.admin.Device()
	review := pendingReview(t, g.TakeOver(f.ctx, owner), 2)
	if g.Info().Owner != owner || len(review.Affected) != 2 {
		t.Fatal("unconfirmed takeover")
	}
	ok(t, g.TakeOverReviewed(f.ctx, owner, review.Review))
	if remote.bodies != 2 || g.Info().Owner != g.Device() {
		t.Fatal("held data was downloaded again")
	}
}
