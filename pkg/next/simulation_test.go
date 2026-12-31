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

// Seeded schedule, real signed records, age identities and journals. Only
// transport and storage are simulated. Random keys never choose the scenario.
type simulated struct {
	*store.Memory
	fault  string
	before bool
	cap    int
	random *rand.Rand
}

func (r *simulated) Create(ctx context.Context, key string, data []byte) error {
	fault := r.fault != "" && strings.HasPrefix(key, r.fault)
	if fault {
		r.fault = ""
	}
	if fault && r.before {
		return next.ErrFull
	}
	if err := r.Memory.Create(ctx, key, data); err != nil {
		return err
	}
	if fault {
		return errOffline
	}
	return nil
}

func (r *simulated) List(ctx context.Context, prefix string) ([]string, error) {
	names, err := r.Memory.List(ctx, prefix)
	if len(names) > r.cap && len(prefix) == 35 {
		return nil, next.ErrLimit
	}
	r.random.Shuffle(len(names), func(i, j int) { names[i], names[j] = names[j], names[i] })
	return names, err
}

type simulation struct {
	t      *testing.T
	r      *simulated
	d      *device
	scopes [2]next.Scope
	model  [2]map[string]string
}

func newSimulation(t *testing.T, seed uint64) *simulation {
	t.Helper()
	r := &simulated{Memory: store.NewMemory(), random: rand.New(rand.NewPCG(seed, 24)), cap: 3}
	d := &device{keys: keys(t), local: store.NewMemory()}
	c, err := next.Init(t.Context(), r, d.local, d.keys)
	ok(t, err)
	s := c.Info().Scopes[0]
	other, err := c.CreateEnvironment(t.Context(), "other")
	ok(t, err)
	d.Client = c
	return &simulation{t: t, r: r, d: d, scopes: [2]next.Scope{s, other}, model: [2]map[string]string{{}, {}}}
}

func (s *simulation) restart() {
	t := s.t
	c, err := next.Open(t.Context(), s.r, s.d.local, s.d.keys, next.ID{})
	ok(t, err)
	s.d.Client = c
}

func (s *simulation) verify(i int) *next.Status {
	t := s.t
	st, err := s.d.Sync(t.Context(), s.scopes[i])
	ok(t, err)
	if st.Invalid+st.Waiting != 0 || len(st.Files) != len(s.model[i]) {
		t.Fatalf("diverged %v vs %v", st.Files, s.model[i])
	}
	for _, f := range st.Files {
		data, err := s.d.Read(t.Context(), s.scopes[i], f.Name, next.ID{})
		ok(t, err)
		if string(data) != s.model[i][f.Name] {
			t.Fatal("lost successful update", i, f.Name)
		}
	}
	return st
}

func (s *simulation) write(i, step int) {
	t := s.t
	st := s.verify(i)
	e := next.Edit{Name: fmt.Sprintf("item-%d", step%3), Anchor: st.Anchor}
	for _, f := range st.Files {
		if f.Name == e.Name {
			e.Expected = f.Token
		}
	}
	value := fmt.Sprintf("v%d-%d", i, step)
	s.r.fault = []string{"b-", "e-", ""}[s.r.random.IntN(3)]
	s.r.before = s.r.random.IntN(2) == 0
	_, err := s.d.Upload(t.Context(), s.scopes[i], e, strings.NewReader(value))
	if err != nil {
		if !errors.Is(err, errOffline) && !errors.Is(err, next.ErrFull) {
			t.Fatal(err)
		}
		s.restart()
		if p, exists := s.d.Progress(); exists {
			// A failed body PUT cannot change the visible value.
			s.verify(i)
			if step%5 == 0 {
				ok(t, s.d.CancelUpload(p))
				return
			}
			_, err = s.d.Upload(t.Context(), s.scopes[i], e, strings.NewReader(value))
		} else {
			_, err = s.d.Maintain(t.Context())
		}
		ok(t, err)
	}
	s.model[i][e.Name] = value
	s.verify(i)
}

func (s *simulation) seal(i int) {
	t := s.t
	s.r.fault = "r-"
	s.r.before = s.r.random.IntN(2) == 0
	previous := s.d.Pin()
	err := s.d.Cut(t.Context(), s.scopes[i])
	if !errors.Is(err, errOffline) && !errors.Is(err, next.ErrFull) {
		t.Fatal("missing control fault", err)
	}
	s.restart()
	// Reopening reconciles a lost response by reading only. A write
	// rejected for lack of space still requires a new checkpoint.
	if errors.Is(err, next.ErrFull) {
		if s.d.Pin() != previous {
			t.Fatal("reopen published a rejected control")
		}
		ok(t, s.d.Cut(t.Context(), s.scopes[i]))
	}
	if s.d.Pin().Number != previous.Number+1 {
		t.Fatal("expected exactly one accepted checkpoint")
	}
	for {
		n, more, err := s.d.Prune(t.Context(), 3)
		ok(t, err)
		if n > 3 {
			t.Fatal("unbounded sweep")
		}
		if !more {
			break
		}
		s.restart()
	}
	s.verify(i)
}

func TestDSTDeliveryQuotaCrashAndRecovery(t *testing.T) {
	t.Parallel()
	for _, seed := range []uint64{17, 37, 73} {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			s := newSimulation(t, seed)
			for step := range 24 {
				i := s.r.random.IntN(2)
				s.write(i, step)
				if step%8 == 7 {
					s.seal(i)
				}
			}
			for i := range s.scopes {
				s.seal(i)
			}
			if len(s.d.Pending()) != 0 || s.d.CleanupRemaining() != 0 {
				t.Fatal("work lost")
			}
			parts, err := s.r.Memory.List(t.Context(), "b-")
			ok(t, err)
			if len(parts) != len(s.model[0])+len(s.model[1]) {
				t.Fatal("orphan parts", len(parts))
			}
		})
	}
}

func TestBoundedRekeySurvivesCuts(t *testing.T) {
	t.Parallel()
	f := setup(t)
	b := f.newDevice()
	f.join(b, f.s, next.Reader)
	input := bytes.Repeat([]byte("z"), 2*next.ChunkSize+9)
	_, err := f.admin.Upload(f.ctx, f.s, next.Edit{Name: "archive"}, bytes.NewReader(input))
	ok(t, err)
	ok(t, f.admin.SetRole(f.ctx, f.s, b.Device(), next.Reader, ""))
	r := &measured{Memory: f.repo}
	for i := range 3 {
		c, err := next.Open(f.ctx, r, f.admin.local, f.admin.keys, next.ID{})
		ok(t, err)
		f.admin.Client = c
		r.bodies = 0
		ok(t, c.RekeyStep(f.ctx, f.s, 1))
		if r.bodies > 3 {
			t.Fatalf("piece %d reread prior chunks, %d reads", i, r.bodies)
		}
		if i == 0 {
			_, err = c.Upload(f.ctx, f.s, next.Edit{Name: "fresh"}, strings.NewReader("new"))
			ok(t, err)
			ok(t, c.Cut(f.ctx, f.s))
		}
		if (f.status(f.admin).Rewriting == 0) != (i == 2) {
			t.Fatal("wrong old generation count")
		}
	}
	f.prune(1)
	if !bytes.Equal(f.read(f.admin, "archive"), input) {
		t.Fatal("broken rotation")
	}
}

func TestMaintenanceNeverSendsStagedOrOldEdits(t *testing.T) {
	t.Parallel()
	f := setup(t)
	d := f.newDevice()
	f.join(d, f.s, next.Writer)
	id, err := d.Stage(f.ctx, f.s, write("local", ""))
	ok(t, err)
	_, err = d.Maintain(f.ctx)
	ok(t, err)
	if len(f.status(f.admin).Files) != 0 {
		t.Fatal("sent staged draft")
	}
	ok(t, f.admin.SetRole(f.ctx, f.s, d.Device(), next.Writer, next.Reader))
	ok(t, f.admin.SetRole(f.ctx, f.s, d.Device(), next.Reader, next.Writer))
	want(t, d.Send(f.ctx, id), next.ErrLate)
	_, err = d.Maintain(f.ctx)
	ok(t, err)
	if !d.Pending()[0].Review || len(f.status(d).Files) != 0 {
		t.Fatal("automatic rebase")
	}
}

func TestIdleMaintenanceWithoutManualCut(t *testing.T) {
	t.Parallel()
	f := setup(t)
	d := f.newDevice()
	f.join(d, f.s, next.Writer)
	_, err := d.Share(f.ctx, f.s, write("queued", ""))
	ok(t, err)
	for range next.IdleTicks + 2 {
		_, err = f.admin.Maintain(f.ctx)
		ok(t, err)
	}
	if f.status(f.admin).Applied != 0 {
		t.Fatal("small inbox not closed")
	}
	_, err = d.Maintain(f.ctx)
	ok(t, err)
	if len(d.Pending()) != 0 {
		t.Fatal("automatic receipt missed")
	}
	if string(f.read(d, secretFile)) != "queued" {
		t.Fatal("wrong value")
	}
}
