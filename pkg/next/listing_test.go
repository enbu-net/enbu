package next_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/next"
	"github.com/enbu-net/enbu/pkg/next/store"
)

type displayStore struct {
	*store.Memory
	leaves           int
	missing, corrupt bool
}

func (r *displayStore) Get(ctx context.Context, key string) ([]byte, error) {
	if !strings.HasPrefix(key, "l-") {
		return r.Memory.Get(ctx, key)
	}
	r.leaves++
	if r.missing {
		return nil, next.ErrAbsent
	}
	raw, err := r.Memory.Get(ctx, key)
	if err == nil && r.corrupt {
		raw[len(raw)-1] ^= 1
	}
	return raw, err
}

func monitorListing(t *testing.T, f *team, d *device) *displayStore {
	t.Helper()
	r := &displayStore{Memory: f.repo}
	c, err := next.Open(f.ctx, r, d.local, d.keys, next.ID{})
	ok(t, err)
	d.Client = c
	return r
}

func TestListingReusesOnlyVisibleScope(t *testing.T) {
	t.Parallel()
	f := setup(t)
	ok(t, next.SeedPagesForTest(t, f.ctx, f.admin.Client, f.s))
	r := monitorListing(t, f, f.admin)
	first, err := f.admin.Listing(f.ctx, f.s)
	ok(t, err)
	cold := r.leaves
	if len(first.Files) != 4200 || cold < 2 {
		t.Fatal("missing pages")
	}
	_, err = f.admin.Share(f.ctx, f.s, write("new", ""))
	ok(t, err)
	r.leaves = 0
	open, err := f.admin.Listing(f.ctx, f.s)
	ok(t, err)
	if len(open.Files) != 4201 || open.Applied != 1 || r.leaves != 0 {
		t.Fatal("missed the live inbox or downloaded unchanged leaves")
	}
	ok(t, f.admin.Cut(f.ctx, f.s))
	r.leaves = 0
	after, err := f.admin.Listing(f.ctx, f.s)
	ok(t, err)
	if after.Anchor == first.Anchor || len(after.Files) != 4201 || r.leaves != 1 {
		t.Fatalf("after cut, got %d pages", r.leaves)
	}
	other, err := f.admin.CreateEnvironment(f.ctx, "second")
	ok(t, err)
	_, err = f.admin.Listing(f.ctx, other)
	ok(t, err)
	r.leaves = 0
	_, err = f.admin.Listing(f.ctx, f.s)
	ok(t, err)
	if r.leaves != cold {
		t.Fatal("retained a hidden environment")
	}
	t.Logf("initial=%d unchanged=0 one_changed=1 revisit=%d", cold, r.leaves)
}

func TestListingCannotCertifyUnavailableLeaves(t *testing.T) {
	t.Parallel()
	f := setup(t)
	ok(t, next.SeedPagesForTest(t, f.ctx, f.admin.Client, f.s))
	r := monitorListing(t, f, f.admin)
	_, err := f.admin.Listing(f.ctx, f.s)
	ok(t, err)
	before := f.admin.Pin()
	for _, target := range []error{next.ErrAbsent, next.ErrInvalid} {
		r.missing, r.corrupt = errors.Is(target, next.ErrAbsent), errors.Is(target, next.ErrInvalid)
		r.leaves = 0
		st, e := f.admin.Listing(f.ctx, f.s)
		ok(t, e)
		if len(st.Files) != 4200 || r.leaves != 0 {
			t.Fatal("cache miss")
		}
		_, e = f.admin.Sync(f.ctx, f.s)
		want(t, e, target)
		_, e = f.admin.Share(f.ctx, f.s, write("blocked", ""))
		want(t, e, target)
		want(t, f.admin.Cut(f.ctx, f.s), target)
		_, _, e = f.admin.Prune(f.ctx, 512)
		want(t, e, target)
		if f.admin.Pin() != before || r.leaves < 4 {
			t.Fatal("trusted cached leaves in an authoritative operation")
		}
	}
}

func TestListingAccessChange(t *testing.T) {
	t.Parallel()
	f := setup(t)
	b := f.newDevice()
	f.join(b, f.s, next.Writer)
	ok(t, next.SeedPagesForTest(t, f.ctx, f.admin.Client, f.s))
	r := monitorListing(t, f, b)
	st, err := b.Listing(f.ctx, f.s)
	ok(t, err)
	n := r.leaves
	if n == 0 || st.Members[b.Device()] != next.Writer {
		t.Fatal("missing writer")
	}
	// Rights-only changes keep leaf IDs unchanged. The cache must still
	// be dropped before rendering a listing under the new roster.
	ok(t, f.admin.SetRole(f.ctx, f.s, b.Device(), next.Writer, next.Reader))
	r.leaves = 0
	st, err = b.Listing(f.ctx, f.s)
	ok(t, err)
	if r.leaves != n || st.Members[b.Device()] != next.Reader {
		t.Fatal("old access retained")
	}
	ok(t, f.admin.SetRole(f.ctx, f.s, b.Device(), next.Reader, ""))
	st, err = b.Listing(f.ctx, f.s)
	want(t, err, next.ErrDenied)
	if st != nil {
		t.Fatal("listing returned after removal")
	}
}

func TestListingDoesNotReleaseDraft(t *testing.T) {
	t.Parallel()
	f := setup(t)
	b := f.newDevice()
	f.join(b, f.s, next.Writer)
	_, err := b.Share(f.ctx, f.s, write("pending", ""))
	ok(t, err)
	ok(t, f.admin.Cut(f.ctx, f.s))
	_, err = b.Listing(f.ctx, f.s)
	ok(t, err)
	if b.Info().Pending != 1 {
		t.Fatal("a display discarded a local draft")
	}
	_ = f.status(b)
	if b.Info().Pending != 0 {
		t.Fatal("an authoritative receipt failed to release the draft")
	}
}
