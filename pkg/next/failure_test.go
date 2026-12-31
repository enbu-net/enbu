package next_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/next"
	"github.com/enbu-net/enbu/pkg/next/store"
)

var errOffline = errors.New("simulated loss of acknowledgement")

type lostReply struct {
	*store.Memory
	prefix     string
	deleteOnce bool
}

func (l *lostReply) Create(ctx context.Context, k string, b []byte) error {
	if err := l.Memory.Create(ctx, k, b); err != nil {
		return err
	}
	if l.prefix != "" && strings.HasPrefix(k, l.prefix) {
		l.prefix = ""
		return errOffline
	}
	return nil
}

func (l *lostReply) Delete(ctx context.Context, k string) error {
	if err := l.Memory.Delete(ctx, k); err != nil {
		return err
	}
	if l.deleteOnce {
		l.deleteOnce = false
		return errOffline
	}
	return nil
}

func TestResumptionAfterLossOfEveryKindOfReply(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	r := &lostReply{Memory: store.NewMemory(), prefix: "r-"}
	k := keys(t)
	j := store.NewMemory()
	_, err := next.Init(ctx, r, j, k)
	want(t, err, errOffline)
	reopen := func() *next.Client {
		t.Helper()
		c, err := next.Open(ctx, r, j, k, next.ID{})
		ok(t, err)
		return c
	}
	c := reopen()
	s := c.Info().Scopes[0]
	r.prefix = "e-"
	id, err := c.Share(ctx, s, write("must survive", ""))
	want(t, err, errOffline)
	c = reopen()
	ok(t, c.Send(ctx, id))
	status, err := c.Sync(ctx, s)
	ok(t, err)
	if status.Applied != 1 {
		t.Fatal("retry duplicated the update")
	}
	r.prefix = "r-"
	want(t, c.Cut(ctx, s), errOffline)
	c = reopen()
	if c.Info().Number != 1 {
		t.Fatal("retry published another controller")
	}
	r.deleteOnce = true
	_, _, err = c.Prune(ctx, 8)
	want(t, err, errOffline)
	c = reopen()
	_, _, err = c.Prune(ctx, 8)
	ok(t, err)
	actual, err := c.Read(ctx, s, secretFile, next.ID{})
	ok(t, err)
	if string(actual) != "must survive" {
		t.Fatal("lost after resumed deletion")
	}
}

func TestRefuseSubstitutedOrMissingMaterials(t *testing.T) {
	t.Parallel()
	f := setup(t)
	_, err := f.admin.Share(f.ctx, f.s, write(strings.Repeat("data", 24000), ""))
	ok(t, err)
	blobs, err := f.repo.List(f.ctx, "b-")
	ok(t, err)
	if len(blobs) != 1 {
		t.Fatal("expected one chunk")
	}
	raw, err := f.repo.Read(blobs[0])
	ok(t, err)
	ok(t, f.repo.Remove(blobs[0]))
	raw[0] ^= 1
	for _, damaged := range []bool{false, true} {
		if damaged {
			_, err = f.admin.Share(f.ctx, f.s, write(strings.Repeat("data", 24000), ""))
			ok(t, err)
			blobs, err = f.repo.List(f.ctx, "b-")
			ok(t, err)
			ok(t, f.repo.Write(blobs[0], raw))
		}
		ok(t, f.admin.Cut(f.ctx, f.s))
		if len(f.status(f.admin).Files) != 0 {
			t.Fatal("bad material certified")
		}
		if list := f.admin.TakeWithheld(); len(list) != 1 || !list[0].Unusable || list[0].Names[0] != secretFile {
			t.Fatal("exclusion not reported", list)
		}
		for _, p := range f.admin.Pending() {
			if !p.Review {
				t.Fatal("bad material acknowledged")
			}
		}
	}
}

func TestDeclineWrongInviteAndChangedPin(t *testing.T) {
	t.Parallel()
	f := setup(t)
	b, d := f.newDevice(), f.newDevice()
	req, err := b.Request(f.ctx, f.s)
	ok(t, err)
	want(t, f.admin.Admit(f.ctx, f.s, req, d.Device(), next.Writer), next.ErrDenied)
	ok(t, f.admin.Cut(f.ctx, f.s))
	ok(t, f.admin.Admit(f.ctx, f.s, req, b.Device(), next.Reader))
	ok(t, f.admin.SetRole(f.ctx, f.s, b.Device(), next.Reader, ""))
	want(t, f.admin.Admit(f.ctx, f.s, req, b.Device(), next.Reader), next.ErrLate)
	_, err = next.Open(f.ctx, f.repo, store.NewMemory(), b.keys, next.ID{1})
	want(t, err, next.ErrFork)
	ok(t, f.repo.Write("r-00000000000000000003", []byte("different")))
	_, err = f.admin.Sync(f.ctx, f.s)
	want(t, err, next.ErrFork)
}
