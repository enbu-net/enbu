package next_test

import (
	"testing"

	"github.com/enbu-net/enbu/pkg/next"
)

func TestMergeApprovalIsSpecific(t *testing.T) {
	t.Parallel()
	for _, change := range []string{"reviewer", "checkpoint", "other-file-set"} {
		t.Run(change, func(t *testing.T) {
			t.Parallel()
			r := prepareReview(t, false)
			approval := r.digest
			actor := r.admin
			switch change {
			case "reviewer":
				actor = r.writers[0]
			case "checkpoint":
				ok(t, r.admin.Cut(r.ctx, r.s))
				r.restart(r.admin)
			case "other-file-set":
				// Same name and same proposed bytes, different team and versions.
				approval = prepareReview(t, true).digest
			}
			e := observed(r.team)
			_, err := actor.Accept(r.ctx, r.s, e, approval)
			want(t, err, next.ErrConflict)
			if got := len(r.status(actor).Files[0].Versions); got != 2 {
				t.Fatal("stale approval resolved the conflict", got)
			}
			out, id, err := actor.Suggest(r.ctx, r.s, e)
			ok(t, err)
			if string(out) != editMerged || id == approval {
				t.Fatal("proposal not bound to review")
			}
			_, err = actor.Accept(r.ctx, r.s, e, id)
			ok(t, err)
			r.checkViews(editMerged)
		})
	}
}
