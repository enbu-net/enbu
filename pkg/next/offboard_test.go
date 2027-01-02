package next_test

import (
	"bytes"
	"context"
	"errors"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/enbu-net/enbu/pkg/clock"
	"github.com/enbu-net/enbu/pkg/next"
)

const dayDuration = 24 * time.Hour

func newClock(f *team) *clock.Fake {
	now := clock.NewFakeAt(time.Unix(1700000000, 0))
	next.UseClockForTest(f.admin.Client, now)
	return now
}

func shareArchive(f *team, data []byte) {
	f.t.Helper()
	_, err := f.admin.Upload(f.ctx, f.s, next.Edit{Name: secretFile}, bytes.NewReader(data))
	ok(f.t, err)
	ok(f.t, f.admin.Cut(f.ctx, f.s))
}

type bodyMeter struct {
	*measured
	written, removed, metadata int
}

func (m *bodyMeter) Create(ctx context.Context, key string, data []byte) error {
	if strings.HasPrefix(key, "b-") {
		m.written++
	} else {
		m.metadata += len(data)
	}
	return m.Memory.Create(ctx, key, data)
}
func (m *bodyMeter) Delete(ctx context.Context, key string) error {
	if strings.HasPrefix(key, "b-") {
		m.removed++
	}
	return m.Memory.Delete(ctx, key)
}

func meter(f *team) *bodyMeter {
	f.t.Helper()
	r := &bodyMeter{measured: &measured{Memory: f.repo}}
	c, err := next.Open(f.ctx, r, f.admin.local, f.admin.keys, next.ID{})
	ok(f.t, err)
	f.admin.Client = c
	return r
}

func TestPlannedTerabyteDescriptor(t *testing.T) {
	t.Parallel()
	f := setup(t)
	a, b := f.newDevice(), f.newDevice()
	f.join(a, f.s, next.Reader)
	f.join(b, f.s, next.Writer)
	const length = 1<<40 + 1
	ok(t, next.LargeDescriptorForTest(f.ctx, f.admin.Client, f.s, length))
	r := meter(f)
	now := newClock(f)
	before := f.status(f.admin).Anchor
	want(t, a.Offboard(f.ctx, f.s, before, b.Device(), next.Writer), next.ErrDenied)
	want(t, f.admin.Offboard(f.ctx, f.s, before, a.Device(), next.Writer), next.ErrConflict)
	want(t, f.admin.Offboard(f.ctx, f.s, before, f.admin.Device(), next.Owner), next.ErrDenied)
	ok(t, f.admin.Offboard(f.ctx, f.s, before, a.Device(), next.Reader))
	first := f.status(f.admin)
	want(t, f.admin.Offboard(f.ctx, f.s, before, b.Device(), next.Writer), next.ErrConflict)
	want(t, f.admin.StartRekey(f.ctx, f.s, before), next.ErrConflict)
	now.Advance(29 * dayDuration)
	ok(t, f.admin.Offboard(f.ctx, f.s, first.Anchor, b.Device(), next.Writer))
	p := f.status(f.admin).Protection
	if p.Active != 0 || p.Deferred != 1 || p.DeferredBytes != "1099511627777" || p.Due != first.Protection.Due || p.Due != now.Now().Add(dayDuration).Unix() {
		t.Fatal("incorrect outstanding work", p)
	}
	_, err := f.admin.Maintain(f.ctx)
	ok(t, err)
	now.Advance(dayDuration)
	_, err = f.admin.Maintain(f.ctx)
	ok(t, err)
	p = f.status(f.admin).Protection
	if p.Active != 1 || p.ActiveBytes != p.Bytes || p.Due != 0 || r.bodies+r.written+r.removed != 0 {
		t.Fatal("unexpected transfer or postponement", p, r.bodies, r.written, r.removed)
	}
	t.Logf("descriptor_bytes=%s removals=2 body_get=%d body_put=%d body_delete=%d metadata_create_bytes=%d", p.Bytes, r.bodies, r.written, r.removed, r.metadata)
}

func TestPlannedReplacementSupersedesWork(t *testing.T) {
	t.Parallel()
	f := setup(t)
	d, writer := f.newDevice(), f.newDevice()
	f.join(d, f.s, next.Reader)
	f.join(writer, f.s, next.Writer)
	shareArchive(f, []byte("original"))
	if string(f.read(d, secretFile)) != "original" {
		t.Fatal("missing initial access")
	}
	r := meter(f)
	now := newClock(f)
	ok(t, f.admin.Offboard(f.ctx, f.s, f.status(f.admin).Anchor, d.Device(), next.Reader))
	if r.bodies+r.written != 0 || string(f.read(writer, secretFile)) != "original" {
		t.Fatal("retransmission or access loss")
	}
	_, err := d.Sync(f.ctx, f.s)
	want(t, err, next.ErrDenied)
	_, err = writer.Upload(f.ctx, f.s, observed(f), strings.NewReader("superseded"))
	ok(t, err)
	ok(t, f.admin.Cut(f.ctx, f.s))
	_, err = d.Read(f.ctx, f.s, secretFile, next.ID{})
	want(t, err, next.ErrDenied)
	now.Advance(31 * dayDuration)
	_, err = f.admin.Maintain(f.ctx)
	ok(t, err)
	p := f.status(f.admin).Protection
	if p.Active+p.Deferred != 0 || p.Due != 0 || r.written != 0 || string(f.read(writer, secretFile)) != "superseded" {
		t.Fatal("natural replacement was repeated", p)
	}
	f.prune(3)
}

func TestStrictThenPlannedDuringRewrite(t *testing.T) {
	t.Parallel()
	f := setup(t)
	a, b := f.newDevice(), f.newDevice()
	f.join(a, f.s, next.Reader)
	f.join(b, f.s, next.Reader)
	data := bytes.Repeat([]byte{0xfe, 0, 1}, next.ChunkSize/2)
	shareArchive(f, data)
	ok(t, f.admin.SetRole(f.ctx, f.s, a.Device(), next.Reader, ""))
	r := meter(f)
	ok(t, f.admin.RekeyStep(f.ctx, f.s, 1))
	if r.written != 1 {
		t.Fatal("unbounded first tick")
	}
	_, err := f.admin.Upload(f.ctx, f.s, next.Edit{Name: "second"}, strings.NewReader("later"))
	ok(t, err)
	ok(t, f.admin.Offboard(f.ctx, f.s, f.status(f.admin).Anchor, b.Device(), next.Reader))
	p := f.status(f.admin).Protection
	if p.Active != 1 || p.Deferred != 1 || p.DeferredBytes != "5" {
		t.Fatal("floor weakened", p)
	}
	f.restart(f.admin)
	r = meter(f)
	ok(t, f.admin.RekeyStep(f.ctx, f.s, 1))
	st := f.status(f.admin)
	if st.Rewriting != 0 || st.Protection.Deferred != 1 || r.written != 1 {
		t.Fatal("restart discarded work", st.Protection, r.written)
	}
	ok(t, f.admin.StartRekey(f.ctx, f.s, st.Anchor))
	ok(t, f.admin.RekeyStep(f.ctx, f.s, 1))
	f.prune(3)
	if p := f.status(f.admin).Protection; p.Active+p.Deferred != 0 || p.Due != 0 || r.written != 2 || !bytes.Equal(f.read(f.admin, secretFile), data) {
		t.Fatal("repeated or lost file", p, r.written)
	}
}

func TestPlannedHistoryAtDeadline(t *testing.T) {
	t.Parallel()
	f := setup(t)
	d := f.newDevice()
	f.join(d, f.s, next.Reader)
	now := newClock(f)
	shareArchive(f, []byte("undo"))
	ok(t, f.admin.Offboard(f.ctx, f.s, f.status(f.admin).Anchor, d.Device(), next.Reader))
	e := observed(f)
	e.Delete, e.Recycle = true, true
	_, err := f.admin.Share(f.ctx, f.s, []next.Edit{e})
	ok(t, err)
	ok(t, f.admin.Cut(f.ctx, f.s))
	st := f.status(f.admin)
	if st.Protection.Retained != 1 || st.Protection.Due == 0 || !st.Files[0].Restorable {
		t.Fatal("untracked old parent")
	}
	now.Advance(30 * dayDuration)
	_, err = f.admin.Maintain(f.ctx)
	ok(t, err)
	f.prune(3)
	parts, err := f.repo.List(f.ctx, "b-")
	ok(t, err)
	st = f.status(f.admin)
	if len(parts) != 0 || st.Protection.Due != 0 || len(st.Files) > 0 && st.Files[0].Restorable {
		t.Fatal("old undo bytes survived sweep")
	}
}

func TestDSTPlannedRotation(t *testing.T) {
	t.Parallel()
	for _, fault := range []string{"quota", "lost-ack", "rollback", "offline", "urgent", "recovery"} {
		t.Run(fault, func(t *testing.T) {
			t.Parallel()
			plannedSchedule(t, fault)
		})
	}
}

func plannedSchedule(t *testing.T, fault string) {
	t.Helper()
	f := setup(t)
	a, b := f.newDevice(), f.newDevice()
	f.join(a, f.s, next.Reader)
	if fault == "recovery" {
		raw, err := b.Request(f.ctx, next.Scope{})
		ok(t, err)
		ok(t, f.admin.DesignateRecovery(f.ctx, raw, b.Device()))
	} else {
		f.join(b, f.s, next.Reader)
	}
	now := newClock(f)
	shareArchive(f, []byte("safe"))
	ok(t, f.admin.Offboard(f.ctx, f.s, f.status(f.admin).Anchor, a.Device(), next.Reader))
	f.restart(f.admin)
	next.UseClockForTest(f.admin.Client, now)
	switch fault {
	case "urgent":
		ok(t, f.admin.EmergencyRemove(f.ctx, f.s, f.status(f.admin).Anchor, b.Device(), next.Reader))
	case "recovery":
		ok(t, f.admin.DisableRecovery(f.ctx, b.Device()))
	default:
		delay := 30 * dayDuration
		if fault == "rollback" {
			delay = -time.Second
		}
		if fault == "offline" {
			delay = 183 * dayDuration
		}
		now.Advance(delay)
		_, err := f.admin.Maintain(f.ctx)
		ok(t, err)
	}
	if p := f.status(f.admin).Protection; p.Due != 0 || p.Active != 1 {
		t.Fatal("activation lost", p)
	}
	if fault == "quota" || fault == "lost-ack" {
		interruptRotation(f, fault)
	}
	f.restart(f.admin)
	_, err := f.admin.Maintain(f.ctx)
	ok(t, err)
	f.prune(1)
	names, err := f.repo.List(f.ctx, "b-")
	ok(t, err)
	if len(names) != 1 || string(f.read(f.admin, secretFile)) != "safe" || f.status(f.admin).Rewriting != 0 {
		t.Fatal("recovery lost data or left debris", len(names))
	}
	_, err = a.Sync(f.ctx, f.s)
	want(t, err, next.ErrDenied)
}

func interruptRotation(f *team, fault string) {
	f.t.Helper()
	r := &simulated{Memory: f.repo, random: rand.New(rand.NewPCG(125, 42)), cap: 100, fault: "b-", before: fault == "quota"}
	c, err := next.Open(f.ctx, r, f.admin.local, f.admin.keys, next.ID{})
	ok(f.t, err)
	err = c.RekeyStep(f.ctx, f.s, 1)
	if !errors.Is(err, errOffline) && !errors.Is(err, next.ErrFull) {
		f.t.Fatal("fault not injected", err)
	}
}

func TestRightsOnlyKeepsPagesAndWraps(t *testing.T) {
	t.Parallel()
	f := setup(t)
	d := f.newDevice()
	f.join(d, f.s, next.Writer)
	ok(t, next.SeedPagesForTest(t, f.ctx, f.admin.Client, f.s))
	f.prune(512)
	before, err := f.repo.List(f.ctx, "l-")
	ok(t, err)
	slices.Sort(before)
	old := next.RosterForTest(t, f.admin.Client, f.s)
	if len(before) == 0 {
		t.Fatal("test needs a paged index")
	}
	_ = f.status(d)
	ok(t, f.admin.SetRole(f.ctx, f.s, d.Device(), next.Writer, next.Reader))
	_, err = d.Share(f.ctx, f.s, write("lost", ""))
	want(t, err, next.ErrDenied)
	f.prune(512)
	f.restart(d)
	if f.status(d).Members[d.Device()] != next.Reader {
		t.Fatal("stale roster accepted")
	}
	after, err := f.repo.List(f.ctx, "l-")
	ok(t, err)
	slices.Sort(after)
	current := next.RosterForTest(t, f.admin.Client, f.s)
	if !slices.Equal(before, after) || current != old {
		t.Fatal("reissued key material or pages")
	}
	ok(t, f.admin.SetRole(f.ctx, f.s, d.Device(), next.Reader, next.Writer))
	_, err = d.Share(f.ctx, f.s, write("accepted", ""))
	ok(t, err)
	ok(t, f.admin.SetRole(f.ctx, f.s, d.Device(), next.Writer, ""))
	if next.RosterForTest(t, f.admin.Client, f.s) == current {
		t.Fatal("removed reader retained envelope")
	}
	t.Logf("unchanged encrypted index pages=%d", len(after))
}

func TestFreshPartRequests(t *testing.T) {
	t.Parallel()
	f := setup(t)
	b := f.newDevice()
	f.join(b, f.s, next.Reader)
	r := meter(f)
	data := bytes.Repeat([]byte{4, 2}, next.ChunkSize+1)
	_, err := f.admin.Upload(f.ctx, f.s, next.Edit{Name: secretFile}, bytes.NewReader(data))
	ok(t, err)
	if r.written != 3 || r.bodies != 3 {
		t.Fatal("fresh upload did not read back exactly once", r.written, r.bodies)
	}
	ok(t, f.admin.SetRole(f.ctx, f.s, b.Device(), next.Reader, ""))
	r.bodies, r.written = 0, 0
	ok(t, f.admin.RekeyStep(f.ctx, f.s, 3))
	if r.bodies != 6 || r.written != 3 {
		t.Fatal("unexpected rekey body requests", r.bodies, r.written)
	}
	if !bytes.Equal(f.read(f.admin, secretFile), data) {
		t.Fatal("broken rekey")
	}
}
