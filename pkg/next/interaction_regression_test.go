package next_test

import (
	"testing"

	"github.com/enbu-net/enbu/pkg/next"
)

func TestIndependentCreationsKeepBoth(t *testing.T) {
	t.Parallel()
	f := setup(t)
	w := f.newDevice()
	f.join(w, f.s, next.Writer)
	first, err := w.Stage(f.ctx, f.s, write(localText, ""))
	ok(t, err)
	second, err := f.admin.Share(f.ctx, f.s, write(remoteText, ""))
	ok(t, err)
	ok(t, w.Send(f.ctx, first))
	for range 2 {
		f.restart(w)
		file := f.status(w).Files[0]
		if len(file.Versions) != 2 || file.Related {
			t.Fatal("independent creations treated as related")
		}
		_, _, err = w.Suggest(f.ctx, f.s, observed(f))
		want(t, err, next.ErrConflict)
		for id, text := range map[next.ID]string{first: localText, second: remoteText} {
			got, e := w.Read(f.ctx, f.s, secretFile, id)
			ok(t, e)
			if string(got) != text {
				t.Fatal("independent creation lost")
			}
		}
		ok(t, f.admin.Cut(f.ctx, f.s))
		f.prune(16)
	}
}

func TestNoImplicitTakeoverAfterTotalLoss(t *testing.T) {
	t.Parallel()
	f := setup(t)
	editor, reader := f.newDevice(), f.newDevice()
	f.join(editor, f.s, next.Writer)
	f.join(reader, f.s, next.Reader)
	reviewGuardian(t, f)
	// The only available devices are ordinary members. Neither the most
	// privileged member nor a newly invited device gets a management role.
	owner := f.admin.Device()
	tip := f.admin.Pin()
	for _, d := range []*device{editor, reader, f.newDevice()} {
		f.restart(d)
		want(t, d.TakeOver(f.ctx, owner), next.ErrDenied)
		if d.Info().Owner != owner || d.Pin().Head != tip.Head {
			t.Fatal("lost owner silently replaced")
		}
	}
}
