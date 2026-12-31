package next_test

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	wire "github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/next"
	"github.com/enbu-net/enbu/pkg/next/store"
)

var errStorageDown = errors.New("storage offline")

// offline fails every read with one prefix without saying it is absent.
type offline struct {
	*store.Memory
	prefix string
}

func (r *offline) Get(ctx context.Context, k string) ([]byte, error) {
	if r.prefix != "" && strings.HasPrefix(k, r.prefix) {
		return nil, errStorageDown
	}
	return r.Memory.Get(ctx, k)
}

func (f *team) litter() (string, string) {
	f.t.Helper()
	p := next.InboxForTest(f.status(f.admin).Anchor)
	batch, odd := p+"mmm-"+strings.Repeat("0", 64), p+"zzz"
	ok(f.t, f.repo.Create(f.ctx, batch, []byte("junk")))
	ok(f.t, f.repo.Create(f.ctx, odd, []byte("junk")))
	return batch, odd
}

func TestUnsignedObjectsNeverStopWork(t *testing.T) {
	t.Parallel()
	for name, act := range map[string]func(*team, *device, *device) error{
		"cut":    func(f *team, _, _ *device) error { return f.admin.Cut(f.ctx, f.s) },
		"admit":  func(f *team, _, _ *device) error { f.join(f.newDevice(), f.s, next.Reader); return nil },
		"remove": func(f *team, _, r *device) error { return f.admin.SetRole(f.ctx, f.s, r.Device(), next.Reader, "") },
		"reduce": func(f *team, w, _ *device) error {
			return f.admin.SetRole(f.ctx, f.s, w.Device(), next.Writer, next.Reader)
		},
		"configure": func(f *team, _, _ *device) error {
			return f.admin.ConfigureEnvironment(f.ctx, f.s, f.status(f.admin).Anchor, "renamed", false)
		},
		"batch": func(f *team, _, _ *device) error {
			_, err := f.admin.CheckpointBatch(f.ctx, f.s, f.status(f.admin).Anchor)
			return err
		},
		"offboard": func(f *team, _, r *device) error {
			return f.admin.Offboard(f.ctx, f.s, f.status(f.admin).Anchor, r.Device(), next.Reader)
		},
		"recovery": func(f *team, _, _ *device) error {
			d := f.newDevice()
			req, err := d.Request(f.ctx, next.Scope{})
			ok(f.t, err)
			return f.admin.DesignateRecovery(f.ctx, req, d.Device())
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := setup(t)
			w, r := f.newDevice(), f.newDevice()
			f.join(w, f.s, next.Writer)
			f.join(r, f.s, next.Reader)
			f.litter()
			_, err := w.Share(f.ctx, f.s, write("small", ""))
			ok(t, err)
			_, err = w.Upload(f.ctx, f.s, next.Edit{Name: "streamed"}, bytes.NewReader(make([]byte, 100000)))
			ok(t, err)
			st, err := f.admin.InspectFiles(f.ctx, f.s)
			ok(t, err)
			if st.Invalid != 2 || st.Applied != 2 || st.Waiting != 0 {
				t.Fatal("miscounted inbox", st.Invalid, st.Applied, st.Waiting)
			}
			ok(t, act(f, w, r))
			st = f.status(f.admin)
			if len(st.Files) != 2 || st.Invalid+st.Waiting+st.Applied != 0 {
				t.Fatal("checkpoint lost a signed change or kept the litter", st)
			}
			if list := f.admin.TakeWithheld(); len(list) != 0 {
				t.Fatal("litter reported as somebody's work", list)
			}
		})
	}
}

func TestQuarantinedObjectsAreReclaimedNotAcknowledged(t *testing.T) {
	t.Parallel()
	f := setup(t)
	batch, _ := f.litter()
	ok(t, f.admin.Cut(f.ctx, f.s))
	f.prune(10)
	_, err := f.repo.Read(batch)
	want(t, err, next.ErrAbsent)
}

// Only proof about an object excludes it. An outage always stops the cut.
func TestOutageNeverExcludesAChange(t *testing.T) {
	t.Parallel()
	for _, prefix := range []string{"e-", "b-"} {
		f := setup(t)
		_, err := f.admin.Share(f.ctx, f.s, write(strings.Repeat("data", 24000), ""))
		ok(t, err)
		r := &offline{Memory: f.repo}
		c, err := next.Open(f.ctx, r, f.admin.local, f.admin.keys, next.ID{})
		ok(t, err)
		r.prefix = prefix
		want(t, c.Cut(f.ctx, f.s), errStorageDown)
		r.prefix = ""
		if c.Info().Number != 0 || len(c.TakeWithheld()) != 0 {
			t.Fatal("outage closed the inbox")
		}
		ok(t, c.Cut(f.ctx, f.s))
	}
}

func TestMissingDependencyWithholdsOnlyItsChain(t *testing.T) {
	t.Parallel()
	f := setup(t)
	w := f.newDevice()
	f.join(w, f.s, next.Writer)
	ok(t, next.ForgeForTest(f.ctx, w.Client, f.s, "orphan", func(e *wire.Edit) {
		e.Observed = []wire.VersionID{{Artifact: e.Artifact, Commit: wire.StatementID{7}}}
	}))
	_, err := w.Share(f.ctx, f.s, write("fine", ""))
	ok(t, err)
	st := f.status(f.admin)
	if st.Waiting != 1 || len(st.Withheld) != 1 || st.Withheld[0].Author != w.Device() || st.Withheld[0].Names[0] != "orphan" {
		t.Fatal("cause not identified", st.Withheld)
	}
	f.join(f.newDevice(), f.s, next.Reader)
	list := f.admin.TakeWithheld()
	if len(list) != 1 || list[0].Unusable || list[0].Names[0] != "orphan" || len(f.admin.TakeWithheld()) != 0 {
		t.Fatal("silently dropped", list)
	}
	if string(f.read(f.admin, secretFile)) != "fine" {
		t.Fatal("unrelated change withheld")
	}
}

// Excluding a damaged edit exposes the one it replaced, which can be
// damaged too. The last complete version must survive all of this.
func TestDamagedBodiesFallBackToLastCompleteVersion(t *testing.T) {
	t.Parallel()
	f := setup(t)
	w := f.newDevice()
	f.join(w, f.s, next.Writer)
	_, err := w.Share(f.ctx, f.s, write("complete", ""))
	ok(t, err)
	for i := range 2 {
		before, err := f.repo.List(f.ctx, "b-")
		ok(t, err)
		_, err = w.Upload(f.ctx, f.s, next.Edit{Name: secretFile, Expected: f.status(w).Files[0].Token}, strings.NewReader(strings.Repeat("x", 90000+i)))
		ok(t, err)
		after, err := f.repo.List(f.ctx, "b-")
		ok(t, err)
		for _, k := range after {
			if !strings.Contains(strings.Join(before, " "), k) {
				ok(t, f.repo.Remove(k))
				ok(t, f.repo.Create(f.ctx, k, []byte("damaged")))
			}
		}
	}
	_, err = w.Share(f.ctx, f.s, []next.Edit{{Name: "other", Data: []byte("kept")}})
	ok(t, err)
	ok(t, f.admin.Cut(f.ctx, f.s))
	if string(f.read(f.admin, secretFile)) != "complete" || string(f.read(f.admin, "other")) != "kept" {
		t.Fatal("lost a complete version")
	}
	if list := f.admin.TakeWithheld(); len(list) != 2 {
		t.Fatal("exclusions not reported", list)
	}
	f.status(w)
	if p := w.Pending(); len(p) != 2 || !p[0].Review || !p[1].Review {
		t.Fatal("withheld change acknowledged", p)
	}
}

func TestSenderCannotSupplyDerivedMetadata(t *testing.T) {
	t.Parallel()
	f := setup(t)
	huge := strings.Repeat("x", 16<<20)
	for _, change := range []func(*wire.Edit){
		func(e *wire.Edit) { e.Value.Metadata.Annotations["note"] = huge },
		func(e *wire.Edit) { e.Value.Metadata.Annotations["parents"] = "forged" },
		func(e *wire.Edit) { e.Value.Metadata.Tags = []string{"tag"} },
	} {
		ok(t, next.ForgeForTest(f.ctx, f.admin.Client, f.s, "crafted", change))
	}
	if st := f.status(f.admin); st.Invalid != 3 || len(st.Files) != 0 {
		t.Fatal("accepted sender metadata", st)
	}
	ok(t, f.admin.Cut(f.ctx, f.s))
}
