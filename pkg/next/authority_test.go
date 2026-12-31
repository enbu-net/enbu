package next_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/next"
	"github.com/enbu-net/enbu/pkg/next/store"
)

func reviewGuardian(t *testing.T, f *team) *device {
	t.Helper()
	g := f.newDevice()
	proof, err := g.Request(f.ctx, next.Scope{})
	ok(t, err)
	ok(t, f.admin.DesignateRecovery(f.ctx, proof, g.Device()))
	return g
}

func pendingReview(t *testing.T, err error, count int) *next.ReviewRequiredError {
	t.Helper()
	r, ok := errors.AsType[*next.ReviewRequiredError](err)
	if !ok || r.Changes != count || r.Review == (next.ID{}) {
		t.Fatalf("expected a review of %d changes, got %v", count, err)
	}
	return r
}

// A missing unconfirmed body must not block revocation in every other
// environment, settle any missing body or leak snapshots on each retry.
func TestRecoveryMissingPartReview(t *testing.T) {
	t.Parallel()
	for _, takeover := range []bool{true, false} {
		name := "disable"
		if takeover {
			name = "takeover"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			missingBodyReview(t, takeover)
		})
	}
}

func missingBodyReview(t *testing.T, takeover bool) {
	t.Helper()
	f := setup(t)
	_, err := f.admin.NewScope(f.ctx)
	ok(t, err)
	g := reviewGuardian(t, f)
	healthy, busy := f.admin.Info().Scopes[0], f.admin.Info().Scopes[1]
	_, err = f.admin.Upload(f.ctx, busy, next.Edit{Name: "sent.bin"}, strings.NewReader("data"))
	ok(t, err)
	bodies, err := f.repo.List(f.ctx, "b-")
	ok(t, err)
	if len(bodies) != 1 {
		t.Fatal("expected a single part")
	}
	ok(t, f.repo.Remove(bodies[0]))
	attempt := func(review next.ID) error {
		if takeover {
			return g.TakeOverReviewed(f.ctx, f.admin.Device(), review)
		}
		return f.admin.DisableRecoveryReviewed(f.ctx, g.Device(), review)
	}
	before, bytes := f.repo.Size()
	head := f.admin.Pin()
	var review next.ID
	for range 3 {
		p := pendingReview(t, attempt(next.ID{}), 1)
		if len(p.Affected) != 2 || p.Affected[1].Changes != 1 {
			t.Fatal("wrong hold preview")
		}
		review = p.Review
	}
	n, after := f.repo.Size()
	if n != before || bytes != after || head != f.admin.Pin() {
		t.Fatal("preflight published or leaked data")
	}
	_, err = f.admin.Share(f.ctx, healthy, write("another pending edit", ""))
	ok(t, err)
	want(t, attempt(review), next.ErrConflict)
	p := pendingReview(t, attempt(next.ID{}), 2)
	ok(t, attempt(p.Review))
	active, old := f.admin, g
	if takeover {
		active, old = g, f.admin
	}
	st, err := active.Sync(f.ctx, busy)
	ok(t, err)
	if len(st.Files) != 0 {
		t.Fatal("certified missing upload")
	}
	_, err = active.Share(f.ctx, healthy, write("new", ""))
	ok(t, err)
	_, err = old.Read(f.ctx, healthy, secretFile, next.ID{})
	want(t, err, next.ErrDenied)
}

type authorityRemote struct {
	*store.Memory
	reads, snapshots int
	blockDelete      bool
}

func (r *authorityRemote) Get(ctx context.Context, k string) ([]byte, error) {
	if strings.HasPrefix(k, "b-") {
		r.reads++
		return nil, context.DeadlineExceeded
	}
	return r.Memory.Get(ctx, k)
}

func (r *authorityRemote) Create(ctx context.Context, k string, b []byte) error {
	if strings.HasPrefix(k, "s-") {
		r.snapshots++
		if r.blockDelete && r.snapshots == 2 {
			return next.ErrFull
		}
	}
	return r.Memory.Create(ctx, k, b)
}

func (r *authorityRemote) Delete(ctx context.Context, k string) error {
	if r.blockDelete {
		return next.ErrDenied
	}
	return r.Memory.Delete(ctx, k)
}

func attachAuthorityRemote(t *testing.T, f *team, d *device, r *authorityRemote) {
	t.Helper()
	c, err := next.Open(f.ctx, r, d.local, d.keys, next.ID{})
	ok(t, err)
	d.Client = c
}

func TestInterruptedAuthorityStage(t *testing.T) {
	t.Parallel()
	f := setup(t)
	_, err := f.admin.NewScope(f.ctx)
	ok(t, err)
	g := reviewGuardian(t, f)
	f.prune(512)
	before, err := f.repo.List(f.ctx, "")
	ok(t, err)
	r := &authorityRemote{Memory: f.repo, blockDelete: true}
	attachAuthorityRemote(t, f, f.admin, r)
	want(t, f.admin.DisableRecovery(f.ctx, g.Device()), next.ErrFull)
	if r.snapshots != 2 {
		t.Fatal("did not exercise a partial stage")
	}
	f.restart(f.admin)
	_, err = f.admin.Maintain(f.ctx)
	ok(t, err)
	after, err := f.repo.List(f.ctx, "")
	ok(t, err)
	slices.Sort(before)
	slices.Sort(after)
	if !slices.Equal(before, after) {
		t.Fatal("unpublished objects not reclaimed or foreign objects removed")
	}
	_ = f.status(g)
	ok(t, f.admin.DisableRecovery(f.ctx, g.Device()))
	_, err = g.Sync(f.ctx, f.s)
	want(t, err, next.ErrDenied)
}

func TestLargeAuthorityReview(t *testing.T) {
	t.Parallel()
	f := setup(t)
	g := reviewGuardian(t, f)
	w := f.newDevice()
	f.join(w, f.s, next.Writer)
	_, err := w.Upload(f.ctx, f.s, next.Edit{Name: "pending"}, strings.NewReader(strings.Repeat("x", 4*next.ChunkSize+1)))
	ok(t, err)
	r := &authorityRemote{Memory: f.repo}
	attachAuthorityRemote(t, f, f.admin, r)
	attachAuthorityRemote(t, f, g, r)
	me := f.admin.Device()
	a := pendingReview(t, g.TakeOver(f.ctx, me), 1)
	b := pendingReview(t, f.admin.DisableRecovery(f.ctx, g.Device()), 1)
	st := f.status(f.admin)
	d := pendingReview(t, f.admin.SetRoleAt(f.ctx, f.s, st.Anchor, w.Device(), next.Writer, next.Reader), 1)
	want(t, g.TakeOverReviewed(f.ctx, me, b.Review), next.ErrConflict)
	want(t, f.admin.DisableRecoveryReviewed(f.ctx, g.Device(), a.Review), next.ErrConflict)
	want(t, f.admin.DowngradeReviewed(f.ctx, f.s, st.Anchor, w.Device(), b.Review), next.ErrConflict)
	ok(t, f.admin.DowngradeReviewed(f.ctx, f.s, st.Anchor, w.Device(), d.Review))
	if r.reads != 0 {
		t.Fatal("read a pending large object")
	}
	_, err = w.Share(f.ctx, f.s, write("no", ""))
	want(t, err, next.ErrDenied)
	if pending := w.Pending(); len(pending) != 1 || !pending[0].Review {
		t.Fatal("unconfirmed edit lost")
	}
}

func TestRecoverySlowBodyReview(t *testing.T) {
	t.Parallel()
	f := setup(t)
	g := reviewGuardian(t, f)
	_, err := f.admin.Upload(f.ctx, f.s, next.Edit{Name: "pending"}, strings.NewReader("small"))
	ok(t, err)
	r := &authorityRemote{Memory: f.repo}
	attachAuthorityRemote(t, f, g, r)
	p := pendingReview(t, g.TakeOver(f.ctx, f.admin.Device()), 1)
	ok(t, g.TakeOverReviewed(f.ctx, f.admin.Device(), p.Review))
	if r.reads != 1 || g.Info().Owner != g.Device() {
		t.Fatal("retried unreadable body or lost takeover")
	}
}

func TestRemoveDeviceAcrossEnvironments(t *testing.T) {
	t.Parallel()
	f := setup(t)
	scope, err := f.admin.NewScope(f.ctx)
	ok(t, err)
	other, err := f.admin.NewScope(f.ctx)
	ok(t, err)
	reader, another := f.newDevice(), f.newDevice()
	f.join(reader, f.s, next.Reader)
	f.join(reader, scope, next.Writer)
	f.join(another, scope, next.Reader)
	id := reader.Device()
	_, err = reader.PreviewDeviceRemoval(f.ctx, id)
	want(t, err, next.ErrDenied)
	_, err = f.admin.PreviewDeviceRemoval(f.ctx, f.admin.Device())
	want(t, err, next.ErrDenied)
	old, err := f.admin.PreviewDeviceRemoval(f.ctx, id)
	ok(t, err)
	if len(old.Affected) != 2 {
		t.Fatal("included unrelated scope")
	}
	_, err = reader.Share(f.ctx, scope, write("arrived late", ""))
	ok(t, err)
	want(t, f.admin.RemoveDevice(f.ctx, id, old.Review), next.ErrConflict)
	plan, err := f.admin.PreviewDeviceRemoval(f.ctx, id)
	ok(t, err)
	want(t, f.admin.RemoveDevice(f.ctx, another.Device(), plan.Review), next.ErrConflict)
	start := f.admin.Pin().Number
	before, err := f.admin.Describe(f.ctx, other)
	ok(t, err)
	ok(t, f.admin.RemoveDevice(f.ctx, id, plan.Review))
	if f.admin.Pin().Number != start+1 || !f.admin.AtAnchor(other, before.Anchor) {
		t.Fatal("not a single targeted publication")
	}
	for _, s := range []next.Scope{f.s, scope} {
		_, err = reader.Sync(f.ctx, s)
		want(t, err, next.ErrDenied)
	}
	b, err := another.Read(f.ctx, scope, secretFile, next.ID{})
	ok(t, err)
	if string(b) != "arrived late" {
		t.Fatal("dropped a valid change")
	}
}
func TestTwoInvitationsOnUsedDevice(t *testing.T) {
	t.Parallel()
	f := setup(t)
	other, err := f.admin.NewScope(f.ctx)
	ok(t, err)
	pin := f.admin.Pin().ForAdmission()
	k := keys(t)
	local := store.NewMemory()
	d, err := next.OpenAt(f.ctx, f.repo, local, k, pin)
	ok(t, err)
	period := d.AdmissionPeriod()
	req, err := d.Request(f.ctx, f.s)
	ok(t, err)
	ok(t, f.admin.Admit(f.ctx, f.s, req, d.Device(), next.Writer))
	_, err = d.Listing(f.ctx, f.s)
	ok(t, err)
	if d.AdmissionPeriod() != period {
		t.Fatal("changed admission period")
	}
	joined, err := next.OpenAt(f.ctx, f.repo, local, k, pin)
	t.Logf("second invitation after opening the first approved environment: %v", err)
	ok(t, err)
	_, err = joined.Request(f.ctx, other)
	ok(t, err)
	d2, err := next.OpenAt(f.ctx, f.repo, store.NewMemory(), keys(t), pin)
	ok(t, err)
	_, err = d2.Request(f.ctx, other)
	ok(t, err)
	t.Logf("same second invitation on new device: %v", err)
	d3, err := next.OpenAt(f.ctx, f.repo, local, k, f.admin.Pin().ForAdmission())
	ok(t, err)
	_, err = d3.Request(f.ctx, other)
	ok(t, err)
	ok(t, f.admin.SetRole(f.ctx, f.s, d.Device(), next.Writer, next.Reader))
	_, err = next.OpenAt(f.ctx, f.repo, local, k, pin)
	want(t, err, next.ErrLate)
}

func TestRecoveryWarnsBeforeFirstMaintenance(t *testing.T) {
	t.Parallel()
	for _, action := range []string{"disable-recovery", "takeover"} {
		t.Run(action, func(t *testing.T) {
			t.Parallel()
			f := setup(t)
			_, err := f.admin.NewScope(f.ctx)
			ok(t, err)
			visible, hidden := f.admin.Info().Scopes[0], f.admin.Info().Scopes[1]
			g := reviewGuardian(t, f)
			w := f.newDevice()
			f.join(w, hidden, next.Writer)
			_, err = w.Upload(f.ctx, hidden, next.Edit{Name: "large.bin"}, strings.NewReader("existing stream"))
			ok(t, err)
			ok(t, f.admin.Cut(f.ctx, hidden))
			owner := f.admin
			if action == "disable-recovery" {
				ok(t, owner.DisableRecovery(f.ctx, g.Device()))
			} else {
				ok(t, g.TakeOver(f.ctx, f.admin.Device()))
				owner = g
			}
			_, err = owner.Listing(f.ctx, visible)
			ok(t, err)
			t.Logf("same visible scope after %s: unfinished=%t, pending=%d", action, owner.Unfinished(), len(owner.Pending()))
			if !owner.Unfinished() {
				t.Fatal("missed protection warning")
			}
			f.restart(owner)
			_, err = owner.Listing(f.ctx, visible)
			ok(t, err)
			t.Logf("same after restart: unfinished=%t", owner.Unfinished())
			if !owner.Unfinished() {
				t.Fatal("missed protection after restart")
			}
			hiddenView, err := owner.Listing(f.ctx, hidden)
			ok(t, err)
			t.Logf("after switching to second scope: unfinished=%t, protection.active=%d", owner.Unfinished(), hiddenView.Protection.Active)
			if !owner.Unfinished() || hiddenView.Protection.Active != 1 {
				t.Fatal("expected deferred warning")
			}
		})
	}
}
