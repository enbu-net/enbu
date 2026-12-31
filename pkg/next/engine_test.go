package next_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/next"
	"github.com/enbu-net/enbu/pkg/next/store"
	"github.com/enbu-net/enbu/pkg/signing"
)

func ok(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func want(t *testing.T, err, target error) {
	t.Helper()
	if !errors.Is(err, target) {
		t.Fatalf("wanted %v, got %v", target, err)
	}
}

func keys(t *testing.T) next.Keys {
	t.Helper()
	pair, err := age.GenerateKeyPair()
	ok(t, err)
	seed := make([]byte, signing.SoftwareSeedSize)
	rand.Read(seed)
	signer, err := signing.NewSoftwareSigner(seed)
	clear(seed)
	ok(t, err)
	t.Cleanup(func() { _ = signer.Close() })
	return next.Keys{Identity: pair.Identity, Recipient: pair.PublicKey, Signer: signer}
}

type device struct {
	*next.Client
	local *store.Memory
	keys  next.Keys
}

type team struct {
	t     *testing.T
	ctx   context.Context
	repo  *store.Memory
	admin *device
	s     next.Scope
}

func setup(t *testing.T) *team {
	t.Helper()
	f := &team{t: t, ctx: t.Context(), repo: store.NewMemory()}
	a := &device{keys: keys(t), local: store.NewMemory()}
	client, err := next.Init(f.ctx, f.repo, a.local, a.keys)
	ok(t, err)
	a.Client = client
	f.admin = a
	f.s = client.Info().Scopes[0]
	return f
}

func (f *team) newDevice() *device {
	a := &device{keys: keys(f.t), local: store.NewMemory()}
	c, err := next.OpenAt(f.ctx, f.repo, a.local, a.keys, f.admin.Pin())
	ok(f.t, err)
	a.Client = c
	return a
}

func (f *team) join(d *device, s next.Scope, role next.Role) {
	req, err := d.Request(f.ctx, s)
	ok(f.t, err)
	ok(f.t, f.admin.Admit(f.ctx, s, req, d.Device(), role))
}

func (f *team) restart(d *device) {
	c, err := next.Open(f.ctx, f.repo, d.local, d.keys, next.ID{})
	ok(f.t, err)
	d.Client = c
}
func (f *team) status(d *device) *next.Status {
	st, err := d.Sync(f.ctx, f.s)
	ok(f.t, err)
	return st
}
func (f *team) prune(n int) {
	for range 8192 {
		deleted, more, err := f.admin.Prune(f.ctx, n)
		ok(f.t, err)
		if deleted > n {
			f.t.Fatal("delete budget exceeded")
		}
		if !more {
			return
		}
	}
	f.t.Fatal("pruning never finished")
}
func (f *team) read(d *device, name string) []byte {
	b, err := d.Read(f.ctx, f.s, name, next.ID{})
	ok(f.t, err)
	return b
}

const secretFile = "private.bin"

func write(data, token string) []next.Edit {
	return []next.Edit{{Name: secretFile, Data: []byte(data), Expected: token}}
}

func TestConcurrentEditDeleteAndAtomicResolution(t *testing.T) {
	t.Parallel()
	f := setup(t)
	b := f.newDevice()
	f.join(b, f.s, next.Writer)
	_, err := f.admin.Share(f.ctx, f.s, write("first", ""))
	ok(t, err)
	base := f.status(b).Files[0].Token
	staged, err := b.Stage(f.ctx, f.s, []next.Edit{{Name: secretFile, Delete: true, Expected: base}, {Name: "new", Data: []byte("2")}})
	ok(t, err)
	_, err = f.admin.Share(f.ctx, f.s, write("second", base))
	ok(t, err)
	ok(t, b.Send(f.ctx, staged))
	st := f.status(f.admin)
	if len(st.Files) != 2 || st.Applied != 3 {
		t.Fatal("partial batch")
	}
	var conflict next.File
	for _, file := range st.Files {
		if file.Name == secretFile {
			conflict = file
		}
	}
	if len(conflict.Versions) != 2 {
		t.Fatal("lost concurrent version")
	}
	_, err = b.Read(f.ctx, f.s, secretFile, next.ID{})
	want(t, err, next.ErrConflict)
	resolve := write("reviewed", conflict.Token)
	_, err = b.Share(f.ctx, f.s, resolve)
	want(t, err, next.ErrConflict)
	resolve[0].Resolve = true
	_, err = b.Share(f.ctx, f.s, resolve)
	ok(t, err)
	ok(t, f.admin.Cut(f.ctx, f.s))
	f.prune(1)
	f.restart(b)
	if string(f.read(b, secretFile)) != "reviewed" || string(f.read(b, "new")) != "2" {
		t.Fatal("lost after cut")
	}
	if len(f.status(b).Files) != 2 || len(b.Pending()) != 0 {
		t.Fatal("lost coverage")
	}
}

func TestLateDraftAndRemoval(t *testing.T) {
	t.Parallel()
	f := setup(t)
	b := f.newDevice()
	f.join(b, f.s, next.Writer)
	data := bytes.Repeat([]byte("LOCAL_ONLY"), 9000)
	id, err := b.Stage(f.ctx, f.s, []next.Edit{{Name: secretFile, Data: data}})
	ok(t, err)
	ok(t, f.admin.SetRole(f.ctx, f.s, b.Device(), next.Writer, next.Reader))
	want(t, b.Send(f.ctx, id), next.ErrLate)
	_, err = b.Stage(f.ctx, f.s, write("x", ""))
	want(t, err, next.ErrDenied)
	ok(t, f.admin.SetRole(f.ctx, f.s, b.Device(), next.Reader, ""))
	f.join(b, f.s, next.Writer)
	for range 10 {
		ok(t, f.admin.Cut(f.ctx, f.s))
	}
	f.prune(100)
	f.restart(b)
	if items := b.Pending(); len(items) != 1 || !items[0].Review {
		t.Fatal("draft silently forgotten")
	}
	got, err := b.Recover(id, secretFile)
	ok(t, err)
	if !bytes.Equal(got, data) {
		t.Fatal("draft changed")
	}
	want(t, b.Send(f.ctx, id), next.ErrLate)
	if len(f.status(b).Files) != 0 {
		t.Fatal("late write applied")
	}
	ok(t, b.Forget(id))
}

func TestTwoRemovalsRestartAndLargeMaterial(t *testing.T) {
	t.Parallel()
	f := setup(t)
	b, d := f.newDevice(), f.newDevice()
	f.join(b, f.s, next.Reader)
	f.join(d, f.s, next.Reader)
	x := bytes.Repeat([]byte("highly confidential!"), 230000)
	_, err := f.admin.Share(f.ctx, f.s, []next.Edit{{Name: "left", Data: x}, {Name: "right", Data: x}})
	ok(t, err)
	ok(t, f.admin.SetRole(f.ctx, f.s, b.Device(), next.Reader, ""))
	ok(t, f.admin.Rekey(f.ctx, f.s, 1))
	f.restart(f.admin)
	if f.status(f.admin).Rewriting != 1 {
		t.Fatal("missing progress")
	}
	ok(t, f.admin.SetRole(f.ctx, f.s, d.Device(), next.Reader, ""))
	if f.status(f.admin).Rewriting != 2 {
		t.Fatal("failed to reset for second removal")
	}
	ok(t, f.admin.Rekey(f.ctx, f.s, 2))
	f.prune(3)
	if f.status(f.admin).Rewriting != 0 || !bytes.Equal(f.read(f.admin, "left"), x) {
		t.Fatal("incomplete rewrite")
	}
	for _, who := range []*device{b, d} {
		_, err := who.Sync(f.ctx, f.s)
		want(t, err, next.ErrDenied)
	}
	assertPrivate(t, f.repo, "highly confidential!")
}

func assertPrivate(t *testing.T, r *store.Memory, needle string) {
	t.Helper()
	names, err := r.List(t.Context(), "")
	ok(t, err)
	for _, name := range names {
		raw, err := r.Read(name)
		ok(t, err)
		if bytes.Contains(raw, []byte(needle)) || strings.Contains(name, needle) {
			t.Fatal("plaintext in persisted bytes")
		}
	}
}

func TestRecoveryCoversEveryScope(t *testing.T) {
	t.Parallel()
	f := setup(t)
	g := f.newDevice()
	proof, err := g.Request(f.ctx, next.Scope{})
	ok(t, err)
	ok(t, f.admin.DesignateRecovery(f.ctx, proof, g.Device()))
	extra, err := f.admin.NewScope(f.ctx)
	ok(t, err)
	_, err = f.admin.Share(f.ctx, extra, write("from-new", ""))
	ok(t, err)
	ok(t, g.TakeOver(f.ctx, f.admin.Device()))
	f.restart(g)
	b, err := g.Read(f.ctx, extra, secretFile, next.ID{})
	ok(t, err)
	if string(b) != "from-new" || len(g.Info().Guardians) != 0 || !slices.Contains(g.Info().Scopes, f.s) {
		t.Fatal("partial recovery")
	}
	want(t, f.admin.Cut(f.ctx, f.s), next.ErrDenied)
	_, err = f.admin.Sync(f.ctx, extra)
	want(t, err, next.ErrDenied)
}

func TestSameNameInSeparateEnvironments(t *testing.T) {
	t.Parallel()
	f := setup(t)
	b := f.newDevice()
	second, err := f.admin.NewScope(f.ctx)
	ok(t, err)
	f.join(b, f.s, next.Reader)
	first := []byte("confidential-1\r\n")
	other := []byte{0xff, 0, 0x81, 0x0a, 0x0d}
	_, err = f.admin.Share(f.ctx, f.s, write(string(first), ""))
	ok(t, err)
	_, err = f.admin.Share(f.ctx, second, write(string(other), ""))
	ok(t, err)
	_, err = b.Read(f.ctx, second, secretFile, next.ID{})
	want(t, err, next.ErrDenied)
	f.join(b, second, next.Reader)
	got, err := b.Read(f.ctx, second, secretFile, next.ID{})
	ok(t, err)
	if !bytes.Equal(got, other) || !bytes.Equal(f.read(b, secretFile), first) {
		t.Fatal("same-name files crossed environments")
	}
	ok(t, f.admin.SetRole(f.ctx, second, b.Device(), next.Reader, ""))
	_, err = b.Read(f.ctx, second, secretFile, next.ID{})
	want(t, err, next.ErrDenied)
	if !bytes.Equal(f.read(b, secretFile), first) {
		t.Fatal("permission change leaked across environments")
	}
	assertPrivate(t, f.repo, "confidential-")
	assertPrivate(t, f.admin.local, secretFile)
}
