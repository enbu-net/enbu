package next

import (
	"context"
	"crypto/rand"
	"slices"

	wire "github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// A busy environment must not postpone its checkpoint forever.
const relistAttempts = 3

func (v *view) trimTombstones() {
	applying := map[wire.StatementID]bool{}
	for _, id := range v.applied {
		applying[id] = true
	}
	// Retain the full observation set while edits are in conflict or
	// undo is possible. A deletion-only group expires together once it
	// has survived a full checkpoint, even for duplicate deletions.
	retain := map[wire.ArtifactID]bool{}
	for id, x := range v.live {
		if x.Value != nil || applying[id.Commit] && v.access != (ID{}) || v.snap.History[id.Artifact] != nil {
			retain[id.Artifact] = true
		}
	}
	for id := range v.live {
		if !retain[id.Artifact] {
			delete(v.live, id)
		}
	}
}

func (v *view) rotate(removed bool) {
	v.retired = append(v.retired, objectKey(accessPrefix, v.access))
	v.expire(true)
	v.access = ID{}
	if removed {
		v.closeAdmissions = true
		v.snap.Rotation.remove(0)
	}
}

func (v *view) retire() []string {
	keep := map[string]bool{}
	for _, x := range v.live {
		for _, key := range chunks(v.scope, x.Value) {
			keep[rangeBase(key)] = true
		}
	}
	v.retainHistory(keep)
	v.retired = append(v.retired, objectKey(snapshotPrefix, v.anchor))
	return slices.DeleteFunc(v.retired, func(k string) bool { return keep[rangeBase(k)] })
}

type rewriteTarget struct {
	id         wire.VersionID
	generation uint64
}

func oldestFirst(a, b rewriteTarget) int {
	if a.generation < b.generation {
		return -1
	}
	if a.generation > b.generation {
		return 1
	}
	return order(a.id, b.id)
}

// A full inventory scan is needed, but the work queue is bounded by the
// requested step. Keep the oldest half whenever two batches accumulate.
func (v *view) rewrites(limit int) []rewriteTarget {
	if !v.snap.Rotation.Active || limit < 1 {
		return nil
	}
	batch := make([]rewriteTarget, 0, min(2*limit, len(v.live)))
	for id, x := range v.live {
		d, _ := descriptor(x.Value)
		if d == nil {
			continue
		}
		clear(d.Key)
		if d.Generation >= v.snap.Rotation.Minimum {
			continue
		}
		batch = append(batch, rewriteTarget{id, d.Generation})
		if len(batch) == 2*limit {
			slices.SortFunc(batch, oldestFirst)
			batch = batch[:limit]
		}
	}
	slices.SortFunc(batch, oldestFirst)
	return batch[:min(len(batch), limit)]
}

func (c *Client) Cut(ctx context.Context, s Scope) error {
	return c.update(ctx, s, func(*view) error { return nil })
}

func (c *Client) updateHolding(ctx context.Context, s Scope, hold *holding, edit func(*view) error) error {
	if err := c.admin(ctx); err != nil {
		return err
	}
	v, err := c.settledView(ctx, s, hold, edit)
	if err != nil {
		return err
	}
	defer v.close()
	if err := c.publishEdit(ctx, v); err != nil {
		return err
	}
	c.noteWithheld(v)
	return c.acknowledge(ctx, v)
}

// Reading new bodies or rewriting old ones can take hours. Include edits
// which arrived meanwhile, and never download a verified stream twice.
// Every edit callback works on a fresh view, so it is safe to repeat. An
// edit in the remaining short window is resubmitted by its own author.
func (c *Client) settledView(ctx context.Context, s Scope, hold *holding, edit func(*view) error) (*view, error) {
	for attempt := 0; ; attempt++ {
		v, err := c.readHolding(ctx, s, hold)
		if err != nil {
			return nil, err
		}
		if err = c.trimWork(v); err == nil {
			err = edit(v)
		}
		if err == nil {
			err = c.verifyNew(ctx, v)
		}
		grown := false
		if err == nil && attempt < relistAttempts {
			var names []string
			names, err = c.inboxNames(ctx, v.anchor)
			grown = len(names) > v.entries
		}
		if err == nil && !grown {
			return v, nil
		}
		v.close()
		if err != nil {
			return nil, err
		}
	}
}

// Single-scope membership changes use the same prepublication journal
// as handovers. Ordinary checkpoints never pay the per-object overhead.
func (c *Client) publishEdit(ctx context.Context, v *view) (err error) {
	authority := v.access == (ID{}) || v.rightsOnly || v.closeAdmissions
	if authority {
		st, e := c.beginStage(ctx)
		if e != nil {
			return e
		}
		defer c.endStage(ctx, st)
	}
	h := c.nextHead()
	if err = c.checkpoint(ctx, h, v); err != nil {
		return err
	}
	if authority && v.snap.Rotation.Active {
		if err = c.rememberProtection([]Scope{v.scope}); err != nil {
			return err
		}
	}
	if err = c.publishWithWork(ctx, h, v.done); err != nil {
		return err
	}
	v.anchor = h.Scopes[v.scope]
	c.trackProtection(v)
	return nil
}

func (c *Client) checkpoint(ctx context.Context, h *control, v *view) error {
	// Every checkpoint, including membership and recovery, can retire
	// previous data. Never certify a replacement we could not read.
	if err := c.verifyNew(ctx, v); err != nil {
		return err
	}
	return c.checkpointVerified(ctx, h, v)
}

// Multi-environment changes first validate every selected inbox against
// one verified parent. Replay uses the same authenticated statement IDs.
func (c *Client) checkpointVerified(ctx context.Context, h *control, v *view) error {
	// Ordinary cuts and other admissions must not invalidate an entire
	// onboarding batch. A withdrawal or change of rights ends that batch.
	if v.closeAdmissions || v.rightsOnly {
		rand.Read(h.Admission[:])
	}
	if len(v.applied) > 0 {
		v.expire(false)
	}
	v.trimTombstones()
	v.refuse()
	if err := c.cover(ctx, v); err != nil {
		return err
	}
	v.finishRotation(c.clock.Now().Unix())
	if err := c.writeSnapshot(ctx, h, v); err != nil {
		return err
	}
	return c.plan(ctx, h, v.scope, v.retire())
}
