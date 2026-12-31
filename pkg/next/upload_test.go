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

type interrupted struct {
	*store.Memory
	parts int
}

func (r *interrupted) Create(ctx context.Context, k string, b []byte) error {
	if err := r.Memory.Create(ctx, k, b); err != nil {
		return err
	}
	if strings.HasPrefix(k, "b-") {
		r.parts++
		if r.parts == 2 {
			return errOffline
		}
	}
	return nil
}

func TestStreamResumeAndBoundedPrune(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	k := keys(t)
	r := &interrupted{Memory: store.NewMemory()}
	local := store.NewMemory()
	c, err := next.Init(ctx, r, local, k)
	ok(t, err)
	scope := c.Info().Scopes[0]
	data := bytes.Repeat([]byte{0xff, 0, 1, 3, 8, 0x80}, 1500000)
	edit := next.Edit{Name: "unsigned.raw"}
	_, err = c.Upload(ctx, scope, edit, bytes.NewReader(data))
	want(t, err, errOffline)
	c, err = next.Open(ctx, r, local, k, c.Genesis())
	ok(t, err)
	p, exists := c.Progress()
	if !exists || p.Confirmed != next.ChunkSize {
		t.Fatal("missing restart position")
	}
	data[0] ^= 1
	_, err = c.Upload(ctx, scope, edit, bytes.NewReader(data))
	want(t, err, next.ErrConflict)
	data[0] ^= 1
	_, err = c.Upload(ctx, scope, edit, bytes.NewReader(data))
	ok(t, err)
	if r.parts != 3 {
		t.Fatalf("retried successful chunks: %d", r.parts)
	}
	if _, exists := c.Progress(); exists {
		t.Fatal("still uploading")
	}
	var out bytes.Buffer
	ok(t, c.Download(ctx, scope, edit.Name, next.ID{}, &out))
	if !bytes.Equal(out.Bytes(), data) {
		t.Fatal("binary mismatch")
	}
	st, err := c.Sync(ctx, scope)
	ok(t, err)
	if st.Files[0].Versions[0].Size != uint64(len(data)) {
		t.Fatal("wrong length")
	}
	ok(t, c.Cut(ctx, scope))
	_, err = c.Share(ctx, scope, []next.Edit{{Name: edit.Name, Expected: st.Files[0].Token, Delete: true}})
	ok(t, err)
	ok(t, c.Cut(ctx, scope))
	for range 32 {
		n, more, err := c.Prune(ctx, 1)
		ok(t, err)
		if n > 1 {
			t.Fatal("over budget")
		}
		if !more {
			break
		}
		c, err = next.Open(ctx, r, local, k, next.ID{})
		ok(t, err)
	}
	names, err := r.List(ctx, "b-")
	ok(t, err)
	if len(names) != 0 {
		t.Fatal("leaked old chunks")
	}
	want(t, c.Download(ctx, scope, edit.Name, next.ID{}, io.Discard), next.ErrMissing)
}

func TestStreamEmptyAndCorruption(t *testing.T) {
	t.Parallel()
	f := setup(t)
	for _, file := range []string{"zero", "bytes"} {
		data := []byte{}
		if file == "bytes" {
			data = []byte{0xff, 0xfe, 0, 1}
		}
		_, err := f.admin.Upload(f.ctx, f.s, next.Edit{Name: file}, bytes.NewReader(data))
		ok(t, err)
		if !bytes.Equal(f.read(f.admin, file), data) {
			t.Fatal("content changed")
		}
	}
	ids, err := f.repo.List(f.ctx, "b-")
	ok(t, err)
	if len(ids) != 1 {
		t.Fatal(ids)
	}
	b, err := f.repo.Read(ids[0])
	ok(t, err)
	b[len(b)-1] ^= 1
	ok(t, f.repo.Write(ids[0], b))
	want(t, f.admin.Download(f.ctx, f.s, "bytes", next.ID{}, io.Discard), next.ErrInvalid)
}
