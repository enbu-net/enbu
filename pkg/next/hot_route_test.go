package next_test

import (
	"context"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/next"
	"github.com/enbu-net/enbu/pkg/next/store"
)

type cappedInbox struct {
	*store.Memory
}

func (r cappedInbox) List(ctx context.Context, p string) ([]string, error) {
	keys, err := r.Memory.List(ctx, p)
	// Two instead of 131,072, including when a single file fills
	// its entire route. The next byte after the route is a separator.
	if err == nil && strings.HasPrefix(p, "e-") && len(keys) > 2 {
		return nil, next.ErrLimit
	}
	return keys, err
}

func TestHotRouteBeyondListLimit(t *testing.T) {
	t.Parallel()
	f := setup(t)
	d := f.newDevice()
	f.join(d, f.s, next.Reader)
	const updates = 7
	var token string
	for i := range updates {
		_, err := f.admin.Share(f.ctx, f.s, write(strings.Repeat("x", i+1), token))
		ok(t, err)
		token = observed(f).Expected
	}
	c, err := next.Open(f.ctx, cappedInbox{f.repo}, f.admin.local, f.admin.keys, next.ID{})
	ok(t, err)
	f.admin.Client = c
	expected := strings.Repeat("x", updates)
	if string(f.read(f.admin, secretFile)) != expected {
		t.Fatal("incomplete single-file read")
	}
	st := f.status(f.admin)
	if st.Applied != updates || st.Invalid+st.Waiting != 0 || len(st.Files) != 1 || st.Files[0].Token != token {
		t.Fatalf("full view lost hot route, applied %d of %d, files %d", st.Applied, updates, len(st.Files))
	}
	ok(t, c.Cut(f.ctx, f.s))
	f.prune(2)
	f.restart(d)
	if string(f.read(d, secretFile)) != expected {
		t.Fatal("checkpoint dropped hot route")
	}
}

// A LIST prefix that overflowed, followed only by empty sublists,
// is not positive evidence that there are no writes left to process.
type unavailablePages struct {
	cappedInbox
}

func (r unavailablePages) List(ctx context.Context, p string) ([]string, error) {
	if strings.HasPrefix(p, "e-") && (!strings.HasSuffix(p, "-") || strings.Count(p, "-") > 2) {
		return nil, nil
	}
	return r.cappedInbox.List(ctx, p)
}

func TestIncompleteSplitBlocksCheckpoint(t *testing.T) {
	t.Parallel()
	f := setup(t)
	for i := range 5 {
		edits := []next.Edit{
			{Name: strings.Repeat("a", i+1), Data: []byte("left")},
			{Name: strings.Repeat("b", i+1), Data: []byte("right")},
		}
		_, err := f.admin.Share(f.ctx, f.s, edits)
		ok(t, err)
	}
	pin := f.admin.Pin()
	remote := cappedInbox{f.repo}
	c, err := next.Open(f.ctx, unavailablePages{remote}, f.admin.local, f.admin.keys, next.ID{})
	ok(t, err)
	want(t, c.Cut(f.ctx, f.s), next.ErrIncomplete)
	if c.Pin() != pin {
		t.Fatal("advanced without seeing any partition")
	}
	c, err = next.Open(f.ctx, remote, f.admin.local, f.admin.keys, next.ID{})
	ok(t, err)
	f.admin.Client = c
	if string(f.read(f.admin, "aaaaa")) != "left" {
		t.Fatal("lost atomic update in single-file fallback")
	}
	ok(t, c.Cut(f.ctx, f.s))
	f.prune(3)
	f.restart(f.admin)
	if len(f.status(f.admin).Files) != 10 || string(f.read(f.admin, "bbbbb")) != "right" {
		t.Fatal("split multi-file inbox lost an update")
	}
}
