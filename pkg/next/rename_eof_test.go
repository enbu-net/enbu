package next_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/next"
	"github.com/enbu-net/enbu/pkg/next/store"
)

type moveInterruption struct {
	*store.Memory
	key     string
	failure error
}

func (r *moveInterruption) Get(ctx context.Context, key string) ([]byte, error) {
	if key == r.key {
		return nil, r.failure
	}
	return r.Memory.Get(ctx, key)
}

func TestRenameRejectsTruncatedSource(t *testing.T) {
	t.Parallel()
	for _, index := range []int{0, 1} {
		t.Run(fmt.Sprint(index), func(t *testing.T) {
			t.Parallel()
			f := setup(t)
			data := bytes.Repeat([]byte{255}, next.ChunkSize+1)
			_, err := f.admin.Upload(f.ctx, f.s, next.Edit{Name: "original"}, bytes.NewReader(data))
			ok(t, err)
			st := f.status(f.admin)
			edit := next.Edit{Name: "original", Expected: st.Files[0].Token, Anchor: st.Anchor}
			keys, err := f.repo.List(f.ctx, "b-")
			ok(t, err)
			slices.Sort(keys)
			failure := io.EOF
			if index == 1 {
				failure = fmt.Errorf("connection closed: %w", io.EOF)
			}
			f.reconnect(f.admin, &moveInterruption{Memory: f.repo, key: keys[index], failure: failure})
			_, err = f.admin.Rename(f.ctx, f.s, edit, "new")
			want(t, err, io.ErrUnexpectedEOF)
			f.restart(f.admin)
			_, err = f.admin.Read(f.ctx, f.s, "new", next.ID{})
			want(t, err, next.ErrMissing)
			got, err := f.admin.Read(f.ctx, f.s, "original", next.ID{})
			ok(t, err)
			if !bytes.Equal(got, data) {
				t.Fatal("original changed")
			}
			id, err := f.admin.Rename(f.ctx, f.s, edit, "new")
			ok(t, err)
			got, err = f.admin.Read(f.ctx, f.s, "new", id)
			ok(t, err)
			if !bytes.Equal(got, data) {
				t.Fatal("retry truncated the file")
			}
		})
	}
}
