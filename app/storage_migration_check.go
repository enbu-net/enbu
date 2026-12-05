package app

import (
	"context"
	"errors"
	"slices"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/wsp"
)

// checkDestination refuses a destination holding anything but refs. A retry
// may find the objects from an earlier partial copy, but must never mix
// another workspace or new target-side writes into this migration.
func (a *App) checkDestination(ctx context.Context, target storage.Store, refs []migrationRef) error {
	allowed := map[migrationRef]bool{}
	for _, ref := range refs {
		allowed[ref] = true
	}
	scopes, err := target.Scopes(ctx)
	if err != nil {
		return storageError(err)
	}
	if len(scopes) > a.Limits.examinedScopes() {
		return apperr.New(apperr.CodeInvalidArgument, "destination has too many scopes to inspect safely", nil)
	}
	requests, err := target.DiscoverRequests(ctx)
	if err != nil {
		return storageError(err)
	}
	for _, r := range requests {
		if !allowed[migrationRef{storage.KindRequest, r.Scope, r.Rev}] {
			return apperr.New(apperr.CodeInvalidArgument, "destination contains data outside this migration; choose an empty destination", nil)
		}
	}
	for _, kind := range []storage.Kind{storage.KindControl, storage.KindState, storage.KindCompaction, storage.KindKeys} {
		buckets := []string{""}
		if kind == storage.KindState || kind == storage.KindCompaction || kind == storage.KindKeys {
			buckets = scopes
		}
		for _, scope := range buckets {
			revs, err := target.Discover(ctx, kind, scope)
			if err != nil {
				return storageError(err)
			}
			for _, rev := range revs {
				if !allowed[migrationRef{kind, scope, rev}] {
					return apperr.New(apperr.CodeInvalidArgument, "destination contains data outside this migration; choose an empty destination", nil)
				}
			}
		}
	}
	return nil
}

// recordMove records the move to storageURL in the Control, in the old storage
// and the new: a device still holding the old enbu.toml finds it there and
// follows (followStorage) instead of writing where nobody reads any more.
// A write that landed in the old storage after the migration last looked
// checked the Control before the move was in it, so it stays behind unless
// copied once the move is recorded; one that checked later carries itself
// (controlUnchanged).
func recordMove(ctx context.Context, fresh *session, target storage.Store, storageURL string, copied []migrationRef) error {
	if fresh.head.Storage == storageURL {
		return nil
	}
	v, err := wsp.UpdateControl(ctx, fresh.store, fresh.view, fresh.signer, func(c *wsp.Control) error {
		c.Storage = storageURL
		return nil
	})
	if err != nil {
		return wspError(err)
	}
	if err := copyRefs(ctx, fresh, target, []migrationRef{{storage.KindControl, "", v.Digest}}, false); err != nil {
		return err
	}
	late, err := collectRefs(ctx, fresh, false)
	if err != nil {
		return err
	}
	// Another device may already have followed, copied a late revision and
	// compacted it away there.
	seen, err := fresh.app.compactedIn(ctx, fresh, target)
	if err != nil {
		return err
	}
	for _, r := range copied {
		seen[r] = true
	}
	for _, ref := range slices.DeleteFunc(late, func(r migrationRef) bool { return seen[r] }) {
		// What a compaction deleted meanwhile needs no copy.
		if err := copyRefs(ctx, fresh, target, []migrationRef{ref}, true); err != nil && !errors.Is(err, storage.ErrNotFound) {
			return err
		}
	}
	return nil
}

// errSourceChanged is a migration finding the source changed while it copied.
var errSourceChanged = apperr.New(apperr.CodeInvalidArgument, "source changed during migration; pause team writes and retry", nil)
