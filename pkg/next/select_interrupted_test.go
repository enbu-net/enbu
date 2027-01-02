package next_test

import (
	"io"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/next"
)

func TestUndoRejectsTruncatedSource(t *testing.T) {
	t.Parallel()
	f := setup(t)
	_, err := f.admin.Upload(f.ctx, f.s, next.Edit{Name: secretFile}, strings.NewReader(originText))
	ok(t, err)
	ok(t, f.admin.Cut(f.ctx, f.s))
	del := observed(f)
	del.Delete, del.Recycle = true, true
	_, err = f.admin.Share(f.ctx, f.s, []next.Edit{del})
	ok(t, err)
	ok(t, f.admin.Cut(f.ctx, f.s))
	keys, err := f.repo.List(f.ctx, "b-")
	ok(t, err)
	if len(keys) != 1 {
		t.Fatal("expected a single recoverable part")
	}
	undo := observed(f)
	f.reconnect(f.admin, &moveInterruption{Memory: f.repo, key: keys[0], failure: io.EOF})
	_, err = f.admin.Select(f.ctx, f.s, undo, next.ID{}, "")
	want(t, err, io.ErrUnexpectedEOF)
	f.restart(f.admin)
	if file := f.status(f.admin).Files[0]; !file.Restorable || file.Token != undo.Expected {
		t.Fatal("partial restore replaced the original")
	}
	_, err = f.admin.Select(f.ctx, f.s, undo, next.ID{}, "")
	ok(t, err)
	if string(f.read(f.admin, secretFile)) != originText {
		t.Fatal("restored the wrong data")
	}
}
