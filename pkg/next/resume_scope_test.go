package next_test

import (
	"bytes"
	"testing"

	"github.com/enbu-net/enbu/pkg/next"
	"github.com/enbu-net/enbu/pkg/next/store"
)

func TestPausedUploadAcrossIdenticalLabels(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	remote := &interrupted{Memory: store.NewMemory()}
	local, k := store.NewMemory(), keys(t)
	c, err := next.Init(ctx, remote, local, k)
	ok(t, err)
	source, err := c.CreateEnvironment(ctx, "同じ環境名")
	ok(t, err)
	other, err := c.CreateEnvironment(ctx, "同じ環境名")
	ok(t, err)
	edit := next.Edit{Name: secretFile}
	buf := bytes.Repeat([]byte{0xfa}, next.ChunkSize+5)
	_, err = c.Upload(ctx, source, edit, bytes.NewReader(buf))
	want(t, err, errOffline)
	c, err = next.Open(ctx, remote, local, k, c.Genesis())
	ok(t, err)
	_, err = c.Upload(ctx, other, edit, bytes.NewReader(buf))
	want(t, err, next.ErrPending)
	pending, exists := c.Progress()
	if !exists || pending.Scope != source || pending.Confirmed != next.ChunkSize {
		t.Fatal("lost transfer position", pending)
	}
	_, err = c.Upload(ctx, source, edit, bytes.NewReader(buf))
	ok(t, err)
	_, err = c.Read(ctx, other, edit.Name, next.ID{})
	want(t, err, next.ErrMissing)
	got, err := c.Read(ctx, source, edit.Name, next.ID{})
	ok(t, err)
	if !bytes.Equal(got, buf) {
		t.Fatal("wrong resumed bytes")
	}
}
