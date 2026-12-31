package next_test

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/next"
	"github.com/enbu-net/enbu/pkg/next/store"
)

// undeletable fails one snapshot PUT and refuses every delete, such as a
// registry connection without the optional cleanup token.
type undeletable struct {
	*store.Memory
	failures int
}

func (r *undeletable) Create(ctx context.Context, k string, b []byte) error {
	if strings.HasPrefix(k, "s-") && r.failures > 0 {
		r.failures--
		return next.ErrFull
	}
	return r.Memory.Create(ctx, k, b)
}

func (r *undeletable) Delete(context.Context, string) error { return next.ErrDenied }

func allObjects(t *testing.T, f *team) []string {
	t.Helper()
	names, err := f.repo.List(f.ctx, "")
	ok(t, err)
	slices.Sort(names)
	return names
}

func TestRevocationProceedsWithoutCleanup(t *testing.T) {
	t.Parallel()
	f := setup(t)
	a, b := f.newDevice(), f.newDevice()
	f.join(a, f.s, next.Reader)
	f.join(b, f.s, next.Reader)
	f.prune(512)
	before := allObjects(t, f)
	f.reconnect(f.admin, &undeletable{Memory: f.repo, failures: 2})
	for range 2 {
		err := f.admin.SetRole(f.ctx, f.s, a.Device(), next.Reader, "")
		want(t, err, next.ErrFull)
		if errors.Is(err, next.ErrDenied) {
			t.Fatal("a cleanup failure obscured the original error", err)
		}
	}
	ok(t, f.admin.SetRole(f.ctx, f.s, a.Device(), next.Reader, ""))
	ok(t, f.admin.EmergencyRemove(f.ctx, f.s, f.status(f.admin).Anchor, b.Device(), next.Reader))
	if f.admin.BacklogForTest() == 0 {
		t.Fatal("the interrupted changes were forgotten")
	}
	_, err := f.admin.Maintain(f.ctx)
	want(t, err, next.ErrDenied)

	// Delete rights return. Only unpublished objects may disappear.
	f.restart(f.admin)
	for range 3 {
		_, err = f.admin.Maintain(f.ctx)
		ok(t, err)
	}
	if f.admin.BacklogForTest() != 0 {
		t.Fatal("cleanup never finished")
	}
	st := f.status(f.admin)
	if len(st.Members) != 1 {
		t.Fatal("published membership damaged", st.Members)
	}
	if after := allObjects(t, f); len(after) > len(before)+2 {
		t.Fatalf("orphans remain: before=%d after=%d", len(before), len(after))
	}
}

func TestPostponedStageIsBounded(t *testing.T) {
	t.Parallel()
	f := setup(t)
	r := &undeletable{Memory: f.repo}
	f.reconnect(f.admin, r)
	for i := range 70 {
		_, err := f.admin.StageForTest(f.ctx, strings.Repeat("x", i+1))
		ok(t, err)
	}
	if n := f.admin.BacklogForTest(); n != 64 {
		t.Fatal("unexpected backlog", n)
	}
	d := f.newDevice()
	f.join(d, f.s, next.Reader)
	f.restart(f.admin)
	_, err := f.admin.Maintain(f.ctx)
	ok(t, err)
	if n := len(checkPrefix(t, f, "l-")); n > 6 {
		t.Fatal("postponed objects remain", n)
	}
	_ = f.status(d)
}

func checkPrefix(t *testing.T, f *team, prefix string) []string {
	t.Helper()
	names, err := f.repo.List(f.ctx, prefix)
	ok(t, err)
	return names
}

func TestPostponedStageOfForeignWorkspaceStops(t *testing.T) {
	t.Parallel()
	f, other := setup(t), setup(t)
	f.reconnect(f.admin, &undeletable{Memory: f.repo})
	_, err := f.admin.StageForTest(f.ctx, "orphan")
	ok(t, err)
	raw, err := f.admin.local.Read("unpublished-membership")
	ok(t, err)
	// The same device keys, but a journal of another workspace.
	local := store.NewMemory()
	c, err := next.OpenAt(f.ctx, other.repo, local, f.admin.keys, other.admin.Pin())
	ok(t, err)
	ok(t, local.Write("unpublished-membership", raw))
	_, err = c.StageForTest(f.ctx, "next")
	want(t, err, next.ErrConflict)
}

// batched exercises the bulk transport without changing its semantics.
type batched struct{ *store.Memory }

func (r batched) DeleteRetired(ctx context.Context, names []string) error {
	if len(names) == 0 {
		return next.ErrLimit
	}
	for _, k := range names {
		if err := r.Delete(ctx, k); err != nil {
			return err
		}
	}
	return nil
}

func TestPruneSkipsStreamInUseAgain(t *testing.T) {
	t.Parallel()
	for _, bulk := range []bool{false, true} {
		for _, limit := range []int{1, 3, 512} {
			f := setup(t)
			w := f.newDevice()
			f.join(w, f.s, next.Writer)
			f.prune(512)
			if bulk {
				f.reconnect(f.admin, batched{f.repo})
			}
			data := bytes.Repeat([]byte("v"), 2*next.ChunkSize+1)
			_, err := w.Upload(f.ctx, f.s, next.Edit{Name: secretFile}, bytes.NewReader(data))
			ok(t, err)
			old, err := w.HeadValueForTest(f.ctx, f.s, secretFile)
			ok(t, err)
			ok(t, f.admin.Cut(f.ctx, f.s))
			_, err = w.Share(f.ctx, f.s, write("small", f.status(w).Files[0].Token))
			ok(t, err)
			ok(t, f.admin.Cut(f.ctx, f.s))
			ok(t, w.Refresh(f.ctx))
			ok(t, w.RepublishStreamForTest(f.ctx, f.s, secretFile, old))
			ok(t, f.admin.Cut(f.ctx, f.s))
			f.prune(limit)
			if !bytes.Equal(f.read(f.admin, secretFile), data) {
				t.Fatal("pruned a stream in use")
			}
			if n := len(checkPrefix(t, f, "g-")); n != 0 {
				t.Fatal("a skipped entry kept its plan", n)
			}
			// The later checkpoint that drops the stream retires it again.
			_, err = f.admin.Share(f.ctx, f.s, write("last", f.status(f.admin).Files[0].Token))
			ok(t, err)
			ok(t, f.admin.Cut(f.ctx, f.s))
			f.prune(limit)
			checkObjects(t, f, "b-", 0)
			if string(f.read(f.admin, secretFile)) != "last" {
				t.Fatal("lost the current version")
			}
		}
	}
}

func outsiderTicket(t *testing.T, f *team, salt byte, count uint64) (string, string) {
	t.Helper()
	x := f.newDevice()
	name, raw, first, err := f.admin.OutsiderTicketForTest(x.CardForTest(), x.keys.Signer, f.s, salt, count)
	ok(t, err)
	ok(t, f.repo.Create(f.ctx, name, raw))
	return name, first
}

func TestFalseExtentCannotStallCleanupOrRecovery(t *testing.T) {
	t.Parallel()
	f := setup(t)
	_, first := outsiderTicket(t, f, 1, 1<<40)
	ok(t, f.repo.Create(f.ctx, first, make([]byte, next.ChunkSize)))
	b, _, p := pausedWriter(t, f)
	ok(t, b.Cancel(f.ctx, p))
	reviewGuardian(t, f)
	for range 3 {
		_, err := f.admin.Maintain(f.ctx)
		ok(t, err)
	}
	checkObjects(t, f, "b-", 0)
	checkObjects(t, f, ticketPrefix, 0)
}

func TestFalseExtentBeyondListingLimit(t *testing.T) {
	t.Parallel()
	f := setup(t)
	_, first := outsiderTicket(t, f, 1, 1<<40)
	base := strings.TrimSuffix(first, "0000000000000000")
	for _, i := range []string{"0000000000000000", "0000000000000001", "0000000000000002"} {
		ok(t, f.repo.Create(f.ctx, base+i, make([]byte, next.ChunkSize)))
	}
	f.reconnect(f.admin, cappedStreams{f.repo})
	for range 3 {
		_, _, err := f.admin.SweepDelegated(f.ctx, next.AutoDeletes)
		ok(t, err)
	}
	checkObjects(t, f, "b-", 0)
	checkObjects(t, f, ticketPrefix, 0)
}

type cappedStreams struct{ next.Remote }

func (r cappedStreams) List(ctx context.Context, prefix string) ([]string, error) {
	if strings.HasPrefix(prefix, "b-") {
		return nil, next.ErrLimit
	}
	return r.Remote.List(ctx, prefix)
}

func TestMemberCancellationPrecedesOutsiders(t *testing.T) {
	t.Parallel()
	f := setup(t)
	for i := range byte(7) {
		_, first := outsiderTicket(t, f, i, 1)
		ok(t, f.repo.Create(f.ctx, first, []byte("junk")))
	}
	b, _, p := pausedWriter(t, f)
	ok(t, b.Cancel(f.ctx, p))
	checkObjects(t, f, "b-", 9)
	n, more, err := f.admin.SweepDelegated(f.ctx, 3)
	ok(t, err)
	if n != 3 || !more || len(checkPrefix(t, f, "b-")) != 7 || b.CleanupRemaining() != 0 {
		t.Fatal("a member waited behind outsiders", n, more)
	}
	for range 7 {
		_, _, err = f.admin.SweepDelegated(f.ctx, 512)
		ok(t, err)
	}
	checkObjects(t, f, "b-", 0)
	checkObjects(t, f, ticketPrefix, 0)
}

// The owner disappears right after adding a recovery device, before it
// could erase anything. The successor still opens the older tickets.
func TestOlderCancellationReachesNewRecovery(t *testing.T) {
	t.Parallel()
	f := setup(t)
	b, _, p := pausedWriter(t, f)
	ok(t, b.Cancel(f.ctx, p))
	f.reconnect(f.admin, &undeletable{Memory: f.repo})
	g := reviewGuardian(t, f)
	checkObjects(t, f, "b-", 2)
	ok(t, g.TakeOver(f.ctx, f.admin.Device()))
	for range 3 {
		_, err := g.Maintain(f.ctx)
		ok(t, err)
	}
	checkObjects(t, f, "b-", 0)
	// The first envelope was never addressed to the successor.
	checkObjects(t, f, ticketPrefix, 1)
}
