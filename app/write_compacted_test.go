//go:build fixture

package app

import (
	"context"
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/apperr"
)

// compactedMeanwhile retries a rollback only when the Control moved since the
// session opened, as a compaction record moves it; any other rollback stays
// one, and a failed reopen keeps the session the call still has to close.
func TestCompactedMeanwhileRetriesOnlyARollbackANewerControlMayExcuse(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	alice, carol, _ := raceSetup(t)
	if err := alice.AddVariable(ctx, Env("a"), "", "MORE", "v2"); err != nil {
		t.Fatal(err)
	}
	rollback := apperr.New(apperr.CodeRollback, "rolled back", nil)
	open := func() *write {
		s, err := carol.openSession(ctx)
		if err != nil {
			t.Fatal(err)
		}
		w := &write{app: carol, s: s, reopen: carol.openSession}
		t.Cleanup(func() { w.close(ctx) })
		return w
	}

	unchanged := open()
	if unchanged.compactedMeanwhile(ctx, rollback) {
		t.Fatal("a rollback under the same Control was retried")
	}

	stale := open()
	if stale.compactedMeanwhile(ctx, apperr.New(apperr.CodeConflict, "conflict", nil)) {
		t.Fatal("a conflict was taken for a rollback")
	}
	opened := stale.s.head.Digest
	if _, err := alice.CompactHistory(ctx, "a", 1); err != nil {
		t.Fatal(err)
	}
	failing := open()
	before := failing.s
	failing.reopen = func(context.Context) (*session, error) { return nil, errors.New("offline") }
	if failing.compactedMeanwhile(ctx, rollback) || failing.s != before {
		t.Fatal("a failed reopen dropped the session")
	}
	if !stale.compactedMeanwhile(ctx, rollback) {
		t.Fatal("a rollback under a Control a compaction moved was not retried")
	}
	if stale.s == nil || stale.s.head.Digest == opened {
		t.Fatal("the retry did not reopen on the newer Control")
	}
}
