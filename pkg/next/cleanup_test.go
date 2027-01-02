package next_test

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/next"
	"github.com/enbu-net/enbu/pkg/next/store"
)

type lossOnDelete struct {
	*interrupted
	fail bool
}

func (r *lossOnDelete) Delete(ctx context.Context, k string) error {
	err := r.Memory.Delete(ctx, k)
	if r.fail && strings.HasPrefix(k, "b-") {
		return errOffline
	}
	return err
}

func TestCancellationIncludesUnconfirmedWrite(t *testing.T) {
	t.Parallel()
	r := &lossOnDelete{interrupted: &interrupted{Memory: store.NewMemory()}}
	k := keys(t)
	j := store.NewMemory()
	c, err := next.Init(t.Context(), r, j, k)
	ok(t, err)
	s := c.Info().Scopes[0]
	_, err = c.Upload(t.Context(), s, next.Edit{Name: "large"}, bytes.NewReader(make([]byte, next.ChunkSize+1)))
	want(t, err, errOffline)
	p, _ := c.Progress()
	ok(t, c.CancelUpload(p))
	names, err := r.List(t.Context(), "b-")
	ok(t, err)
	if len(names) != 0 {
		t.Fatalf("%d orphan parts after cancel", len(names))
	}
}

func TestDeleteRetryAfterLostReply(t *testing.T) {
	t.Parallel()
	r := &lossOnDelete{interrupted: &interrupted{Memory: store.NewMemory()}, fail: true}
	k := keys(t)
	j := store.NewMemory()
	c, err := next.Init(t.Context(), r, j, k)
	ok(t, err)
	s := c.Info().Scopes[0]
	_, err = c.Upload(t.Context(), s, next.Edit{Name: "large"}, bytes.NewReader(make([]byte, next.ChunkSize+1)))
	want(t, err, errOffline)
	p, _ := c.Progress()
	want(t, c.CancelUpload(p), errOffline)
	c, err = next.Open(t.Context(), r, j, k, next.ID{})
	ok(t, err)
	if c.CleanupRemaining() != 2 {
		t.Fatal("lost uncertain deletes")
	}
	r.fail = false
	_, err = c.Upload(t.Context(), s, next.Edit{Name: "large"}, strings.NewReader("safe"))
	ok(t, err)
	for remaining := 1; remaining >= 0; remaining-- {
		n, e := c.SweepCancelled(t.Context(), 1)
		ok(t, e)
		if n != 1 || int(c.CleanupRemaining()) != remaining {
			t.Fatal("cleanup did not honor budget")
		}
	}
	want(t, c.CancelUpload(p), next.ErrConflict)
	b, err := c.Read(t.Context(), s, p.Name, next.ID{})
	ok(t, err)
	if string(b) != "safe" {
		t.Fatal("published stream was deleted")
	}
}

type midstream struct {
	change func()
	input  io.Reader
}

func (r *midstream) Read(buf []byte) (int, error) {
	if r.change != nil {
		r.change()
		r.change = nil
	}
	return r.input.Read(buf)
}

func TestStreamingThroughOrdinaryCut(t *testing.T) {
	t.Parallel()
	for scenario := range 3 {
		f := setup(t)
		b := f.newDevice()
		f.join(b, f.s, next.Writer)
		e := next.Edit{Name: secretFile, Anchor: f.status(b).Anchor}
		src := &midstream{input: strings.NewReader("approved"), change: func() {
			switch scenario {
			case 0:
				ok(t, f.admin.Cut(f.ctx, f.s))
			case 1:
				f.join(f.newDevice(), f.s, next.Reader)
			case 2:
				_, err := f.admin.Share(f.ctx, f.s, write("concurrent", ""))
				ok(t, err)
				ok(t, f.admin.Cut(f.ctx, f.s))
			}
		}}
		_, err := b.Upload(f.ctx, f.s, e, src)
		if scenario == 0 {
			ok(t, err)
			if string(f.read(b, secretFile)) != "approved" {
				t.Fatal("lost accepted edit")
			}
			continue
		}
		if scenario == 1 {
			want(t, err, next.ErrLate)
		} else {
			want(t, err, next.ErrConflict)
		}
		p, exists := b.Progress()
		if !exists || !p.NeedsReview {
			t.Fatal("lost interrupted upload")
		}
		f.restart(b)
		ok(t, b.CancelUpload(p))
	}
}

func TestShorterRetryWithLostAck(t *testing.T) {
	t.Parallel()
	r := &interrupted{Memory: store.NewMemory()}
	c, err := next.Init(t.Context(), r, store.NewMemory(), keys(t))
	ok(t, err)
	s := c.Info().Scopes[0]
	e := next.Edit{Name: "large"}
	data := make([]byte, next.ChunkSize+1)
	_, err = c.Upload(t.Context(), s, e, bytes.NewReader(data))
	want(t, err, errOffline)
	_, err = c.Upload(t.Context(), s, e, bytes.NewReader(data[:next.ChunkSize]))
	want(t, err, next.ErrConflict)
	_, err = c.Upload(t.Context(), s, e, bytes.NewReader(data))
	ok(t, err)
}
