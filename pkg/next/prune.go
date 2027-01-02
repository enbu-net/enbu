package next

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"slices"
	"strings"

	"github.com/enbu-net/enbu/pkg/artifact"
)

const pageSize = 2048

type page struct {
	_       struct{} `cbor:",toarray"`
	Scope   Scope
	Names   []string
	Attempt [16]byte
}

type cursor struct {
	_         struct{} `cbor:",toarray"`
	Number    uint64
	Page      int
	Offset    int
	Chunk     uint64
	Previous  []byte
	Compacted uint64
}

// Store each batch once. New controls never copy the outstanding backlog.
// Only the signed slot references its exact page IDs.
func (c *Client) plan(ctx context.Context, h *control, s Scope, keys []string) error {
	slices.Sort(keys)
	for group := range slices.Chunk(slices.Compact(keys), pageSize) {
		plan := page{Scope: s, Names: group}
		// A failed handover must not retire an identical plan created
		// by another publisher racing for the same control slot.
		if _, staged := c.remote.(*authorityStage); staged {
			rand.Read(plan.Attempt[:])
		}
		raw, err := artifact.EncodeBounded(&plan, maxFrame)
		if err != nil {
			return err
		}
		id := hash(raw)
		if err := put(ctx, c.remote, objectKey(planPrefix, id), raw); err != nil {
			return err
		}
		h.Plans = append(h.Plans, id)
	}
	return nil
}

func allowedName(s Scope, k string) bool {
	if len(k) < 66 {
		return false
	}
	if _, err := hex.DecodeString(k[len(k)-64:]); err != nil {
		return false
	}
	p := k[:len(k)-64]
	if p == receiptPrefix || p == leafPrefix || p == snapshotPrefix || p == accessPrefix || p == chunkPrefix+scopeName(s)+"-" {
		return true
	}
	if len(p) != 39 || !strings.HasPrefix(p, changesPrefix) || p[34] != '-' || p[38] != '-' || !validRoute(p[35:38]) {
		return false
	}
	_, err := hex.DecodeString(p[2:34])
	return err == nil
}

type guard struct {
	anchor  ID
	streams map[string]bool
}

// Before any deletion, revalidate access and independently check all
// active roots. Inbox records can only be retired from a closed inbox.
func (c *Client) protected(ctx context.Context, s Scope) (map[string]bool, error) {
	v, err := c.readRoot(ctx, s)
	if err != nil {
		return nil, err
	}
	defer v.close()
	if g := c.guards[s]; g != nil && g.anchor == v.anchor {
		return g.streams, nil
	}
	if err := c.loadPages(ctx, v, ""); err != nil {
		return nil, err
	}
	keep := map[string]bool{objectKey(accessPrefix, v.access): true}
	for _, x := range v.live {
		for _, k := range chunks(s, x.Value) {
			keep[rangeBase(k)] = true
		}
	}
	for _, refs := range v.snap.Pages {
		for _, id := range refs {
			keep[objectKey(leafPrefix, id)] = true
		}
	}
	for _, r := range v.snap.Receipts {
		for _, p := range r.Pages {
			keep[objectKey(receiptPrefix, p.ID)] = true
		}
	}
	v.retainHistory(keep)
	// Only validated immutable opaque names are cached. Always reread
	// the current root and verify the roster before using this set.
	if c.guards == nil || len(c.guards) >= 4 {
		c.guards = map[Scope]*guard{}
	}
	c.guards[s] = &guard{anchor: v.anchor, streams: keep}
	return keep, nil
}

func (c *Client) deletePage(ctx context.Context, cur *cursor, id ID, limit int) (int, error) {
	raw, err := readID(ctx, c.remote, planPrefix, id)
	if errors.Is(err, ErrAbsent) {
		// A previous successful sweep may have removed the final page marker.
		// Require a strong exact-key absence from the adapter, never a listing.
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	var p page
	if artifact.DecodeBounded(raw, &p, maxFrame) != nil || len(p.Names) > pageSize || cur.Offset > len(p.Names) {
		return 0, ErrInvalid
	}
	keep, err := c.protected(ctx, p.Scope)
	if err != nil {
		return 0, err
	}
	n, err := c.deleteEntries(ctx, cur, &p, keep, limit)
	if err != nil {
		return n, err
	}
	if n == limit {
		return n, ErrPending
	}
	if err := c.remote.Delete(ctx, objectKey(planPrefix, id)); err != nil && !errors.Is(err, ErrAbsent) {
		return n, err
	}
	return n + 1, nil
}

func (c *Client) history(ctx context.Context, cur *cursor) (*control, []byte, error) {
	var old *control
	var err error
	if cur.Number > 0 {
		old, err = decodeHead(cur.Previous)
		if err != nil {
			return nil, nil, err
		}
	}
	raw, err := c.remote.Get(ctx, slot(cur.Number))
	if errors.Is(err, ErrAbsent) && old != nil {
		h, b, jumpErr := c.jump(ctx, old, cur.Previous)
		if jumpErr != nil {
			return nil, nil, jumpErr
		}
		cur.Number, cur.Offset, cur.Page, cur.Chunk = h.Number, 0, 0, 0
		return h, b, nil
	}
	if err != nil {
		return nil, nil, err
	}
	var h *control
	if old != nil && cur.Number != old.Number+1 {
		h, err = summary(old, cur.Previous, raw)
	} else {
		h, err = checkHead(old, cur.Previous, raw, c.Genesis())
	}
	if err != nil {
		return nil, nil, err
	}
	if cur.Number == c.pinned.Number && hash(raw) != hash(c.state.Head) {
		return nil, nil, ErrFork
	}
	return h, raw, nil
}

// Prune executes at most limit deletions, page markers included, and
// bounds catch-up work even when there is nothing to delete. It returns
// more=true when another pass is needed. Interrupted deletes are idempotent.
func (c *Client) Prune(ctx context.Context, limit int) (int, bool, error) {
	if limit <= 0 {
		return 0, true, ErrLimit
	}
	if err := c.admin(ctx); err != nil {
		return 0, true, err
	}
	if c.state.Sweep.Number > c.pinned.Number {
		return 0, false, nil
	}
	st := c.state
	cur := &st.Sweep
	n := 0
	for steps := 0; steps < 128 && n < limit && cur.Number <= c.pinned.Number; steps++ {
		h, raw, err := c.history(ctx, cur)
		if err != nil {
			return n, true, err
		}
		for cur.Page < len(h.Plans) {
			count, err := c.deletePage(ctx, cur, h.Plans[cur.Page], limit-n)
			n += count
			if errors.Is(err, ErrPending) {
				return n, true, c.save(&st)
			}
			if err != nil {
				return n, true, err
			}
			cur.Offset = 0
			cur.Chunk = 0
			cur.Page++
		}
		count, err := c.compact(ctx, h, cur, limit-n)
		n += count
		if errors.Is(err, ErrPending) {
			return n, true, c.save(&st)
		}
		if err != nil {
			return n, true, err
		}
		*cur = cursor{Number: cur.Number + 1, Previous: raw}
	}
	return n, cur.Number <= c.pinned.Number, c.save(&st)
}
