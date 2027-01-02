package next_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/next"
)

type removalRemote struct {
	*lostReply
	bodies int
}

func (r *removalRemote) Get(ctx context.Context, key string) ([]byte, error) {
	if strings.HasPrefix(key, "b-") {
		r.bodies++
	}
	return r.lostReply.Get(ctx, key)
}

func TestLargeInboxRemovalReview(t *testing.T) {
	t.Parallel()
	f := setup(t)
	reader, writer := f.newDevice(), f.newDevice()
	f.join(reader, f.s, next.Reader)
	f.join(writer, f.s, next.Writer)
	_, err := f.admin.Share(f.ctx, f.s, write("complete", ""))
	ok(t, err)
	ok(t, f.admin.Cut(f.ctx, f.s))
	st := f.status(writer)
	data := bytes.Repeat([]byte{0xb2}, 4*next.ChunkSize+1)
	id, err := writer.Upload(f.ctx, f.s, next.Edit{Name: secretFile, Expected: st.Files[0].Token}, bytes.NewReader(data))
	ok(t, err)
	r := &removalRemote{lostReply: &lostReply{Memory: f.repo}}
	f.admin.Client, err = next.Open(f.ctx, r, f.admin.local, f.admin.keys, next.ID{})
	ok(t, err)
	review := func(n int) next.ID {
		t.Helper()
		err := f.admin.SetRoleAt(f.ctx, f.s, st.Anchor, reader.Device(), next.Reader, "")
		want(t, err, next.ErrReviewRequired)
		var check *next.ReviewRequiredError
		if !errors.As(err, &check) || check.Changes != n {
			t.Fatal("missing review details")
		}
		return check.Review
	}
	stop := func(ctx context.Context, token next.ID) error {
		return f.admin.StopReviewed(ctx, f.s, st.Anchor, reader.Device(), next.Reader, token)
	}
	stale := review(1)
	_, err = writer.Share(f.ctx, f.s, []next.Edit{{Name: "late", Data: []byte("new")}})
	ok(t, err)
	want(t, stop(f.ctx, stale), next.ErrConflict)
	latest := review(2)
	want(t, f.admin.StopReviewed(f.ctx, f.s, st.Anchor, writer.Device(), next.Writer, latest), next.ErrConflict)
	ctx, cancel := context.WithCancel(f.ctx)
	cancel()
	want(t, stop(ctx, latest), context.Canceled)
	if f.status(reader).Anchor != st.Anchor {
		t.Fatal("review changed permissions")
	}
	r.prefix = "r-"
	want(t, stop(f.ctx, latest), errOffline)
	if r.bodies != 0 {
		t.Fatal("permission change downloaded unverified bodies")
	}
	f.restart(f.admin)
	want(t, stop(f.ctx, latest), next.ErrConflict)
	verifyHeldChanges(f, reader, writer, id, data)
}

func verifyHeldChanges(f *team, reader, writer *device, id next.ID, data []byte) {
	t := f.t
	t.Helper()
	f.prune(3)
	if string(f.read(f.admin, secretFile)) != "complete" || len(f.status(f.admin).Files) != 1 {
		t.Fatal("certified unverified replacement")
	}
	_, err := f.admin.Share(f.ctx, f.s, []next.Edit{{Name: "future", Data: []byte("restricted")}})
	ok(t, err)
	_, err = reader.Read(f.ctx, f.s, "future", next.ID{})
	want(t, err, next.ErrDenied)
	f.restart(writer)
	_ = f.status(writer)
	drafts := writer.Pending()
	if len(drafts) != 2 || !drafts[0].Review || !drafts[1].Review {
		t.Fatal("held drafts acknowledged or retried")
	}
	out := sha256.New()
	ok(t, writer.RestoreDraft(f.ctx, id, secretFile, out))
	if next.ID(out.Sum(nil)) != sha256.Sum256(data) {
		t.Fatal("held body lost")
	}
}
