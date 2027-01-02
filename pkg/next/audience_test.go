package next_test

import (
	"bytes"
	"io"
	"testing"

	"github.com/enbu-net/enbu/pkg/next"
)

// Pause after one confirmed part, change the environment, then resume.
func TestUploadSurvivesAudienceChange(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(*team, *device){
		"admission": func(f *team, _ *device) { f.join(f.newDevice(), f.s, next.Reader) },
		"removal": func(f *team, d *device) {
			ok(f.t, f.admin.SetRole(f.ctx, f.s, d.Device(), next.Reader, ""))
		},
		"promotion": func(f *team, d *device) {
			ok(f.t, f.admin.SetRole(f.ctx, f.s, d.Device(), next.Reader, next.Writer))
		},
		"label": func(f *team, _ *device) {
			ok(f.t, f.admin.ConfigureEnvironment(f.ctx, f.s, f.status(f.admin).Anchor, "新しい名前", false))
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := setup(t)
			other := f.newDevice()
			f.join(other, f.s, next.Reader)
			b, r, before := pausedWriter(t, f)
			data := make([]byte, next.ChunkSize+1)
			change(f, other)
			// Neither an implicit retry nor maintenance approves the audience.
			_, err := b.Upload(f.ctx, f.s, next.Edit{Name: secretFile}, bytes.NewReader(data))
			want(t, err, next.ErrLate)
			_, err = b.Maintain(f.ctx)
			ok(t, err)
			if n := len(f.status(f.admin).Files); n != 0 {
				t.Fatal("published to an unreviewed audience", n)
			}
			now, paused := b.Progress()
			if !paused || !now.NeedsReview || now.Confirmed != before.Confirmed || now.ID != before.ID {
				t.Fatal("lost confirmed parts", now)
			}
			parts := r.parts
			e := next.Edit{Name: secretFile, Anchor: f.status(b).Anchor}
			_, err = b.Upload(f.ctx, f.s, e, bytes.NewReader(data))
			ok(t, err)
			if r.parts != parts {
				t.Fatal("resent parts that storage already had", r.parts-parts)
			}
			ok(t, f.admin.Cut(f.ctx, f.s))
			if !bytes.Equal(f.read(f.admin, secretFile), data) {
				t.Fatal("wrong contents")
			}
			st := f.status(f.admin)
			if st.Protection.Active+st.Protection.Deferred != 0 {
				t.Fatal("new upload counted as readable by a removed device", st.Protection)
			}
			if name == "removal" {
				_, err = other.Read(f.ctx, f.s, secretFile, next.ID{})
				want(t, err, next.ErrDenied)
			}
		})
	}
}

// The roster changes while the last bytes are on their way.
func TestFinishedUploadWaitsForNewAudience(t *testing.T) {
	t.Parallel()
	f := setup(t)
	b := f.newDevice()
	f.join(b, f.s, next.Writer)
	data := make([]byte, next.ChunkSize+9)
	e := next.Edit{Name: secretFile, Anchor: f.status(b).Anchor}
	_, err := b.Upload(f.ctx, f.s, e, &midstream{input: bytes.NewReader(data), change: func() {
		f.join(f.newDevice(), f.s, next.Reader)
	}})
	want(t, err, next.ErrAudience)
	f.restart(b)
	p, paused := b.Progress()
	if !paused || p.Confirmed != uint64(len(data)) {
		t.Fatal("lost a completely transferred file", p)
	}
	// The old confirmation names the old audience.
	_, err = b.Upload(f.ctx, f.s, e, bytes.NewReader(data))
	want(t, err, next.ErrLate)
	e.Anchor = f.status(b).Anchor
	_, err = b.Upload(f.ctx, f.s, e, bytes.NewReader(data))
	ok(t, err)
	ok(t, b.Download(f.ctx, f.s, secretFile, next.ID{}, io.Discard))
}

func TestUploadStopsWithoutWriteAccess(t *testing.T) {
	t.Parallel()
	f := setup(t)
	b, _, _ := pausedWriter(t, f)
	ok(t, f.admin.SetRole(f.ctx, f.s, b.Device(), next.Writer, next.Reader))
	e := next.Edit{Name: secretFile, Anchor: f.status(b).Anchor}
	_, err := b.Upload(f.ctx, f.s, e, bytes.NewReader(make([]byte, next.ChunkSize+1)))
	want(t, err, next.ErrDenied)
	// Its own unpublished parts can still be surrendered for cleanup.
	p, _ := b.Progress()
	ok(t, b.Cancel(f.ctx, p))
	_, err = f.admin.Maintain(f.ctx)
	ok(t, err)
	checkObjects(t, f, "b-", 0)
}

// Rebinding must not widen what an earlier cancellation ticket can delete.
func TestCancellationAfterRebind(t *testing.T) {
	t.Parallel()
	f := setup(t)
	b, _, p := pausedWriter(t, f)
	name, raw, err := b.CaptureCancellation(p.ID, 2)
	ok(t, err)
	f.join(f.newDevice(), f.s, next.Reader)
	data := make([]byte, next.ChunkSize+1)
	e := next.Edit{Name: secretFile, Anchor: f.status(b).Anchor}
	_, err = b.Upload(f.ctx, f.s, e, bytes.NewReader(data))
	ok(t, err)
	ok(t, f.repo.Create(f.ctx, name, raw))
	_, _, err = f.admin.SweepDelegated(f.ctx, 32)
	want(t, err, next.ErrConflict)
	checkObjects(t, f, "b-", 2)
}
