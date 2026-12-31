package next_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/next"
	"github.com/enbu-net/enbu/pkg/next/store"
)

func TestRestartedMaintenance(t *testing.T) {
	t.Parallel()
	f := setup(t)
	for range 2 {
		_, err := f.admin.NewScope(f.ctx)
		ok(t, err)
	}
	scopes := f.admin.Info().Scopes
	last := scopes[len(scopes)-1]
	d := f.newDevice()
	f.join(d, last, next.Reader)
	_, err := f.admin.Upload(f.ctx, last, next.Edit{Name: secretFile}, strings.NewReader("body"))
	ok(t, err)
	ok(t, f.admin.SetRole(f.ctx, last, d.Device(), next.Reader, ""))
	f.restart(f.admin)
	if !f.admin.Unfinished() {
		t.Fatal("forgot protection before first work tick")
	}
	for _, scope := range scopes[:2] {
		_, err = f.admin.Share(f.ctx, scope, write("one", ""))
		ok(t, err)
	}
	for range len(scopes) * next.IdleTicks {
		f.restart(f.admin)
		_, err = f.admin.Maintain(f.ctx)
		ok(t, err)
	}
	f.restart(f.admin)
	if f.admin.Unfinished() {
		t.Fatal("short sessions never finished work")
	}
	for _, scope := range scopes {
		st, err := f.admin.Sync(f.ctx, scope)
		ok(t, err)
		if len(st.Files) != 1 || st.Applied != 0 || st.Rewriting != 0 {
			t.Fatal("starved environment", scope, st.Applied, st.Rewriting)
		}
	}
}

type failingOutbox struct {
	*store.Memory
	blocked map[string]bool
	paused  bool
}

func (r *failingOutbox) Create(ctx context.Context, key string, data []byte) error {
	if strings.HasPrefix(key, "e-") {
		if r.paused && len(r.blocked) < 4 {
			r.blocked[key] = true
		}
		if r.paused || r.blocked[key] {
			return errOffline
		}
	}
	return r.Memory.Create(ctx, key, data)
}

func TestRetryIsolation(t *testing.T) {
	t.Parallel()
	f := setup(t)
	other, err := f.admin.NewScope(f.ctx)
	ok(t, err)
	r := &failingOutbox{Memory: f.repo, blocked: make(map[string]bool), paused: true}
	reopen := func() {
		t.Helper()
		c, err := next.Open(f.ctx, r, f.admin.local, f.admin.keys, next.ID{})
		ok(t, err)
		f.admin.Client = c
	}
	reopen()
	for i := range 4 {
		_, err = f.admin.Share(f.ctx, f.s, []next.Edit{{Name: fmt.Sprintf("blocked-%d", i), Data: []byte("one")}})
		want(t, err, errOffline)
	}
	_, err = f.admin.Share(f.ctx, other, write("must survive", ""))
	want(t, err, errOffline)
	r.paused = false
	for range next.IdleTicks + 1 {
		reopen()
		tick, err := f.admin.Maintain(f.ctx)
		want(t, err, errOffline)
		if !tick.More {
			t.Fatal("lost pending retries")
		}
	}
	st, err := f.admin.Sync(f.ctx, other)
	ok(t, err)
	if len(st.Files) != 1 || st.Applied != 0 || len(f.admin.Pending()) != 4 {
		t.Fatal("unrelated change did not get sent and acknowledged")
	}
	for _, p := range f.admin.Pending() {
		if p.Scope != f.s || p.Published || p.Review {
			t.Fatal("failed attempt changed the blocked inbox")
		}
	}
	clear(r.blocked)
	_, err = f.admin.Maintain(f.ctx)
	ok(t, err)
	if f.status(f.admin).Applied != 4 {
		t.Fatal("recovery lost a queued edit")
	}
}

type failingReceipt struct {
	*store.Memory
	missing string
}

func (r *failingReceipt) Get(ctx context.Context, key string) ([]byte, error) {
	if key == r.missing {
		return nil, errOffline
	}
	return r.Memory.Get(ctx, key)
}

func TestReceiptIsolation(t *testing.T) {
	t.Parallel()
	f := setup(t)
	_, err := f.admin.NewScope(f.ctx)
	ok(t, err)
	scopes := f.admin.Info().Scopes
	writer := f.newDevice()
	for _, scope := range scopes {
		f.join(writer, scope, next.Writer)
		_, err = writer.Share(f.ctx, scope, write("unconfirmed", ""))
		ok(t, err)
		ok(t, f.admin.Cut(f.ctx, scope))
	}
	st, err := f.admin.Sync(f.ctx, scopes[0])
	ok(t, err)
	r := &failingReceipt{Memory: f.repo, missing: fmt.Sprintf("s-%x", st.Anchor[:])}
	writer.Client, err = next.Open(f.ctx, r, writer.local, writer.keys, next.ID{})
	ok(t, err)
	m, err := writer.Maintain(f.ctx)
	want(t, err, errOffline)
	if p := writer.Pending(); !m.Advanced || len(p) != 1 || p[0].Scope != scopes[0] {
		t.Fatal("one inaccessible scope prevented unrelated acknowledgement", p)
	}
	r.missing = ""
	_, err = writer.Maintain(f.ctx)
	ok(t, err)
	if len(writer.Pending()) != 0 {
		t.Fatal("failed receipt was lost")
	}
}

func TestMaintenanceCacheIsAdvisory(t *testing.T) {
	t.Parallel()
	f := setup(t)
	_, err := f.admin.Share(f.ctx, f.s, write("current", ""))
	ok(t, err)
	for range next.IdleTicks - 1 {
		_, err = f.admin.Maintain(f.ctx)
		ok(t, err)
	}
	pin := f.admin.Pin()
	raw, err := f.admin.local.Read("maintenance")
	ok(t, err)
	raw[len(raw)-1] ^= 1
	ok(t, f.admin.local.Write("maintenance", raw))
	f.restart(f.admin)
	_, err = f.admin.Maintain(f.ctx)
	ok(t, err)
	if f.admin.Pin() != pin || len(f.admin.Pending()) != 1 {
		t.Fatal("invalid hints advanced authority or dropped pending work")
	}
	for range next.IdleTicks - 1 {
		f.restart(f.admin)
		_, err = f.admin.Maintain(f.ctx)
		ok(t, err)
	}
	if f.admin.Pin() == pin || f.admin.Unfinished() {
		t.Fatal("did not recover scheduling progress")
	}
}
