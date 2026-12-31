package next_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/next"
	"github.com/enbu-net/enbu/pkg/next/store"
)

// age seals n nonempty checkpoints and leaves no extra file behind.
func (f *team) age(n int) {
	f.t.Helper()
	for i := range n {
		name := fmt.Sprintf("aging-%d", i)
		_, err := f.admin.Share(f.ctx, f.s, []next.Edit{{Name: name, Data: []byte("x")}})
		ok(f.t, err)
		for _, x := range f.status(f.admin).Files {
			if x.Name == name {
				_, err = f.admin.Share(f.ctx, f.s, []next.Edit{{Name: name, Expected: x.Token, Delete: true}})
				ok(f.t, err)
			}
		}
		ok(f.t, f.admin.Cut(f.ctx, f.s))
	}
	ok(f.t, f.admin.Cut(f.ctx, f.s))
}

// crossing runs another device's action immediately before one request of
// the owner. It models the interval between listing and publication.
type crossing struct {
	*store.Memory
	get, create string
	do          func()
	reads       int
	bodies      int
}

func (r *crossing) fire() {
	if f := r.do; f != nil {
		r.do = nil
		f()
	}
}

func (r *crossing) Get(ctx context.Context, k string) ([]byte, error) {
	if strings.HasPrefix(k, "b-") {
		r.reads++
	}
	if r.get != "" && strings.HasPrefix(k, r.get) {
		r.fire()
	}
	return r.Memory.Get(ctx, k)
}

func (r *crossing) Create(ctx context.Context, k string, b []byte) error {
	if strings.HasPrefix(k, "b-") {
		r.bodies++
	}
	if r.create != "" && strings.HasPrefix(k, r.create) {
		r.fire()
	}
	return r.Memory.Create(ctx, k, b)
}

func (f *team) through(d *device, r next.Remote) {
	c, err := next.Open(f.ctx, r, d.local, d.keys, next.ID{})
	ok(f.t, err)
	d.Client = c
}

func crossed(t *testing.T) (*team, *crossing, *device) {
	t.Helper()
	f := setup(t)
	w := f.newDevice()
	f.join(w, f.s, next.Writer)
	ok(t, w.Refresh(f.ctx))
	r := &crossing{Memory: f.repo, create: "r-"}
	f.through(f.admin, r)
	return f, r, w
}

func (f *team) tick(d *device) {
	f.t.Helper()
	_, err := d.Maintain(f.ctx)
	ok(f.t, err)
}

func (f *team) token(d *device, name string) string {
	for _, x := range f.status(d).Files {
		if x.Name == name {
			return x.Token
		}
	}
	return ""
}

func TestConfirmedEditSurvivesCrossingCut(t *testing.T) {
	t.Parallel()
	f, r, w := crossed(t)
	const path = "/home/plan"
	save := func(text, token string) {
		_, _, err := w.UploadCopy(f.ctx, f.s, next.Edit{Name: "plan", Expected: token}, path, strings.NewReader(text), next.ID{})
		ok(t, err)
	}
	save("v1", "")
	ok(t, f.admin.Cut(f.ctx, f.s))
	prior := f.token(w, "plan")
	r.do = func() { save("v2", prior) }
	ok(t, f.admin.Cut(f.ctx, f.s))
	if string(f.read(f.admin, "plan")) != "v1" {
		t.Fatal("test did not cross publication")
	}
	f.restart(w)
	f.tick(w)
	if p := w.Pending(); len(p) != 1 || p[0].Review || !p[0].Published {
		t.Fatal("still needs a manual review", p)
	}
	st := f.status(f.admin)
	if len(st.Files) != 1 || len(st.Files[0].Versions) != 1 || string(f.read(f.admin, "plan")) != "v2" {
		t.Fatal("confirmed edit not carried forward", st.Files)
	}
	// The local original remains linked, so ordinary editing continues.
	save("v3", st.Files[0].Token)
	ok(t, f.admin.Cut(f.ctx, f.s))
	f.tick(w)
	if len(w.Pending()) != 0 || string(f.read(f.admin, "plan")) != "v3" {
		t.Fatal("receipt not matched after carrying an edit")
	}
}

func TestCutIncludesEditsArrivingDuringVerification(t *testing.T) {
	t.Parallel()
	f, r, w := crossed(t)
	large := bytes.Repeat([]byte("body"), 1<<18)
	_, err := w.Share(f.ctx, f.s, []next.Edit{{Name: "large", Data: large}})
	ok(t, err)
	r.create, r.get = "", "b-"
	r.do = func() {
		_, err := w.Share(f.ctx, f.s, []next.Edit{{Name: "small", Data: []byte("late")}})
		ok(t, err)
	}
	ok(t, f.admin.Cut(f.ctx, f.s))
	if r.reads != 1 {
		t.Fatal("verified body downloaded again", r.reads)
	}
	if len(f.status(f.admin).Files) != 2 || len(f.status(w).Files) != 2 || len(w.Pending()) != 0 {
		t.Fatal("arrival left out")
	}
}

func TestCarriedStreamAndAtomicMove(t *testing.T) {
	t.Parallel()
	f, r, w := crossed(t)
	wr := &crossing{Memory: f.repo}
	f.through(w, wr)
	data := bytes.Repeat([]byte("large"), 1<<18)
	r.do = func() {
		_, err := w.Upload(f.ctx, f.s, next.Edit{Name: "a"}, bytes.NewReader(data))
		ok(t, err)
		e := next.Edit{Anchor: w.visibleAnchor(f), Name: "a", Expected: f.token(w, "a")}
		_, err = w.Rename(f.ctx, f.s, e, "b")
		ok(t, err)
	}
	ok(t, f.admin.Cut(f.ctx, f.s))
	bodies := wr.bodies
	f.tick(w)
	if wr.bodies != bodies {
		t.Fatal("bodies sent again")
	}
	if !bytes.Equal(f.read(f.admin, "b"), data) {
		t.Fatal("lost move")
	}
	if _, err := f.admin.Read(f.ctx, f.s, "a", next.ID{}); err == nil {
		t.Fatal("half of an atomic move")
	}
	ok(t, f.admin.Cut(f.ctx, f.s))
	f.prune(64)
	f.tick(w)
	if !bytes.Equal(f.read(f.admin, "b"), data) || len(w.Pending()) != 0 {
		t.Fatal("unstable after collection")
	}
}

// visibleAnchor names the visible anchor without changing the public client.
func (d *device) visibleAnchor(f *team) next.ID { return f.status(d).Anchor }

func TestCarriedEditConflictsWithNewerVersion(t *testing.T) {
	t.Parallel()
	for _, remove := range []bool{false, true} {
		f, r, w := crossed(t)
		_, err := f.admin.Share(f.ctx, f.s, write("base", ""))
		ok(t, err)
		ok(t, f.admin.Cut(f.ctx, f.s))
		seen := f.token(w, secretFile)
		r.do = func() {
			e := next.Edit{Name: secretFile, Expected: seen, Delete: remove}
			if !remove {
				e.Data = []byte("writer")
			}
			_, err := w.Share(f.ctx, f.s, []next.Edit{e})
			ok(t, err)
		}
		ok(t, f.admin.Cut(f.ctx, f.s))
		_, err = f.admin.Share(f.ctx, f.s, write("owner", seen))
		ok(t, err)
		f.tick(w)
		got := f.status(f.admin).Files[0].Versions
		switch {
		case remove && (len(got) != 1 || got[0].Deleted || len(w.Pending()) != 0):
			t.Fatal("stale deletion removed a newer version", got)
		case !remove && len(got) != 2:
			t.Fatal("newer version replaced unseen", got)
		}
	}
}

func TestOnlyConfirmedEditsForSameAudienceAreCarried(t *testing.T) {
	t.Parallel()
	f, r, w := crossed(t)
	staged, err := w.Stage(f.ctx, f.s, []next.Edit{{Name: "staged", Data: []byte("never")}})
	ok(t, err)
	r.do = func() {
		id, err := w.Share(f.ctx, f.s, []next.Edit{{Name: "forgotten", Data: []byte("x")}})
		ok(t, err)
		ok(t, w.Forget(id))
	}
	ok(t, f.admin.Cut(f.ctx, f.s))
	f.tick(w)
	if p := w.Pending(); len(p) != 1 || p[0].ID != staged || !p[0].Review || len(f.status(f.admin).Files) != 0 {
		t.Fatal("published without permission", p)
	}
	ok(t, w.Forget(staged))
	d := f.newDevice()
	req, err := d.Request(f.ctx, f.s)
	ok(t, err)
	r.do = func() {
		_, err := w.Share(f.ctx, f.s, write("private", ""))
		ok(t, err)
	}
	ok(t, f.admin.Admit(f.ctx, f.s, req, d.Device(), next.Reader))
	f.tick(w)
	if p := w.Pending(); len(p) != 1 || !p[0].Review || len(f.status(d).Files) != 0 {
		t.Fatal("shared with an audience the editor never reviewed")
	}
}

type failedSave struct {
	*store.Memory
	left   int
	landed bool
}

func (j *failedSave) Write(k string, b []byte) error {
	if j.left--; j.left == 0 {
		if j.landed {
			mustWrite(j.Memory.Write(k, b))
		}
		return errOffline
	}
	return j.Memory.Write(k, b)
}

func mustWrite(err error) {
	if err != nil {
		panic(err)
	}
}

// Stop at every local write and at the network. Another process resumes.
func TestInterruptedCarryNeverDuplicates(t *testing.T) {
	t.Parallel()
	for at := 1; at <= 6; at++ {
		for _, landed := range []bool{false, true} {
			f, r, w := crossed(t)
			r.do = func() {
				_, err := w.Share(f.ctx, f.s, write("only once", ""))
				ok(t, err)
			}
			ok(t, f.admin.Cut(f.ctx, f.s))
			j := &failedSave{Memory: w.local, landed: landed, left: at}
			c, err := next.Open(f.ctx, &simulated{Memory: f.repo, fault: "e-", cap: 100, random: rand.New(rand.NewPCG(1, 2))}, j, w.keys, next.ID{})
			if err == nil {
				_, _ = c.Maintain(f.ctx)
			}
			f.restart(w)
			for range 3 {
				f.tick(w)
				ok(t, f.admin.Cut(f.ctx, f.s))
			}
			f.tick(w)
			st := f.status(f.admin)
			if len(st.Files) != 1 || len(st.Files[0].Versions) != 1 || len(w.Pending()) != 0 {
				t.Fatal("lost or duplicated", at, landed, st.Files, w.Pending())
			}
		}
	}
}

func TestEmptyCheckpointsKeepEvidence(t *testing.T) {
	t.Parallel()
	f, _, w := crossed(t)
	_, err := w.Share(f.ctx, f.s, write("content", ""))
	ok(t, err)
	ok(t, f.admin.Cut(f.ctx, f.s))
	_, err = f.admin.Share(f.ctx, f.s, []next.Edit{{Name: secretFile, Expected: f.token(f.admin, secretFile), Delete: true, Recycle: true}})
	ok(t, err)
	for range 30 {
		ok(t, f.admin.Cut(f.ctx, f.s))
	}
	if !f.status(f.admin).Files[0].Restorable {
		t.Fatal("empty checkpoints consumed undo")
	}
	f.tick(w)
	if len(w.Pending()) != 0 {
		t.Fatal("empty checkpoints consumed the receipt")
	}
}

func TestCurrentVersionReplacesExpiredReceipt(t *testing.T) {
	t.Parallel()
	f, _, w := crossed(t)
	_, err := w.Share(f.ctx, f.s, write("content", ""))
	ok(t, err)
	f.age(129)
	f.tick(w)
	if len(w.Pending()) != 0 {
		t.Fatal("an accepted current version still needs review")
	}
}

func TestSteadyEditsAreSealed(t *testing.T) {
	t.Parallel()
	f := setup(t)
	pin := f.admin.Pin()
	for i := range next.OpenTicks + 1 {
		if i%5 == 0 {
			_, err := f.admin.Share(f.ctx, f.s, []next.Edit{{Name: fmt.Sprint(i), Data: []byte("x")}})
			ok(t, err)
		}
		f.tick(f.admin)
	}
	if f.admin.Pin() == pin {
		t.Fatal("a slow stream of edits postponed every checkpoint")
	}
}

// Random crossings at listing, body and control requests. A share that
// returned nil must be live or visibly pending, and live after a tick.
func TestRandomCrossingsLoseNothing(t *testing.T) {
	t.Parallel()
	for seed := range uint64(20) {
		random := rand.New(rand.NewPCG(seed, 71))
		f, r, w := crossed(t)
		w2 := f.newDevice()
		f.join(w2, f.s, next.Writer)
		writers := []*device{w, w2}
		expected := map[string]bool{}
		share := func(i int) {
			d := writers[random.IntN(2)]
			ok(t, d.Refresh(f.ctx))
			data := []byte(fmt.Sprintf("%d-%d", seed, i))
			if random.IntN(4) == 0 {
				data = append(data, bytes.Repeat([]byte("."), 70<<10)...)
			}
			name := fmt.Sprintf("file-%d", i)
			_, err := d.Share(f.ctx, f.s, []next.Edit{{Name: name, Data: data}})
			if err == nil {
				expected[name] = true
			} else if !errors.Is(err, next.ErrLate) {
				t.Fatal(err)
			}
		}
		for step := range 12 {
			r.get, r.create = "", ""
			switch random.IntN(4) {
			case 0:
				r.get = "b-"
			case 1:
				r.create = "s-"
			default:
				r.create = "r-"
			}
			share(2 * step)
			r.do = func() { share(2*step + 1) }
			ok(t, f.admin.Cut(f.ctx, f.s))
			r.do = nil
			check(t, f, writers, expected)
			if random.IntN(3) == 0 {
				f.tick(writers[random.IntN(2)])
			}
			if random.IntN(3) == 0 {
				f.prune(64)
			}
		}
		for _, d := range writers {
			f.restart(d)
			f.tick(d)
		}
		files := f.status(f.admin).Files
		if len(files) != len(expected) {
			for _, x := range files {
				delete(expected, x.Name)
			}
			t.Fatal("edits lost", seed, expected, w.Drafts(), w2.Drafts())
		}
		for _, x := range files {
			if len(x.Versions) != 1 {
				t.Fatal("duplicated", x)
			}
		}
	}
}

func check(t *testing.T, f *team, writers []*device, expected map[string]bool) {
	t.Helper()
	visible := map[string]bool{}
	for _, x := range f.status(f.admin).Files {
		visible[x.Name] = true
	}
	for _, d := range writers {
		ok(t, d.Refresh(f.ctx))
		for _, x := range d.Drafts() {
			if x.Review {
				for _, n := range x.Names {
					visible[n] = true
				}
			}
		}
	}
	for name := range expected {
		if !visible[name] {
			t.Fatal("acknowledged edit neither live nor pending", name)
		}
	}
}
