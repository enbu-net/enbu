package next

import (
	"context"
	"errors"
)

// Cache only immutable ciphertext for the visible environment. The count
// bound also limits map overhead for unusually small leaves.
const (
	listingBytes = 128 << 20
	listingPages = 16384
)

type listingCache struct {
	anchor       ID
	count, ticks int
	scope        Scope
	access       ID
	pages        map[ID][]byte
	size         int
}

// InspectFiles reads a secondary view for a file picker or batch. It never
// advances the main window's pending-change notification cursor, switches
// its page cache to another environment, or acknowledges an outbox.
func (c *Client) InspectFiles(ctx context.Context, s Scope) (*Status, error) {
	if err := c.refresh(ctx); err != nil {
		return nil, err
	}
	v, err := c.readView(ctx, s)
	if err != nil {
		return nil, err
	}
	defer v.close()
	if v.invalid+v.pending != 0 {
		return nil, ErrIncomplete
	}
	return v.status(), nil
}

// Listing is for display only. It refreshes control, membership, root and
// inbox directly from storage. Cached pages provide no proof of remote
// durability. Sync, downloads, publication, maintenance and GC all use
// their own authoritative reads. Listing never acknowledges an outbox.
func (c *Client) Listing(ctx context.Context, s Scope) (*Status, error) {
	if err := c.refresh(ctx); err != nil {
		c.listed = nil
		return nil, err
	}
	v, err := c.readRoot(ctx, s)
	if err != nil {
		c.listed = nil
		return nil, err
	}
	defer v.close()
	// Even a complete listing cannot be written as a snapshot.
	v.partial = true
	c.prepareListing(v)
	for k, refs := range v.snap.Pages {
		for _, id := range refs {
			if err := c.displayLeaf(ctx, v, k, id); err != nil {
				return nil, err
			}
		}
	}
	if err := c.readInbox(ctx, v); err != nil {
		return nil, err
	}
	c.listed.anchor = v.anchor
	c.listed.count = len(v.applied) + v.pending + v.invalid
	return v.status(), nil
}

// Reuse only IDs reachable from the new authenticated root. Rights-only
// changes can reuse the same leaf IDs, so bind to the access ID as well.
func (c *Client) prepareListing(v *view) {
	next := &listingCache{scope: v.scope, access: v.access, pages: map[ID][]byte{}}
	old := c.listed
	c.listed = next
	if old == nil || old.scope != v.scope || old.access != v.access {
		return
	}
	for _, refs := range v.snap.Pages {
		for _, id := range refs {
			if enc := old.pages[id]; enc != nil {
				next.pages[id] = enc
				next.size += len(enc)
				delete(old.pages, id)
			}
		}
	}
}

func (c *Client) displayLeaf(ctx context.Context, v *view, k string, id ID) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	cache := c.listed
	if enc := cache.pages[id]; enc != nil {
		if len(enc) <= MaxObject && hash(enc) == id {
			return v.openLeaf(k, id, enc)
		}
		delete(cache.pages, id)
		cache.size -= len(enc)
	}
	enc, err := readID(ctx, c.remote, leafPrefix, id)
	if err != nil {
		return err
	}
	if err := v.openLeaf(k, id, enc); err != nil {
		return err
	}
	cache.keep(id, enc)
	return nil
}

func (cache *listingCache) keep(id ID, enc []byte) {
	if len(cache.pages) >= listingPages || len(enc) > listingBytes-cache.size {
		return
	}
	// A Remote may return a slice into a much larger allocation.
	b := make([]byte, len(enc))
	copy(b, enc)
	cache.pages[id] = b
	cache.size += len(b)
}

// ListingDue is a display hint after Maintain. Even if the owner is away,
// an idle window notices unsealed uploads. Probe append-only inboxes once
// per ten idle ticks. Avoid replaying an outage-sized inbox every five
// minutes. Full refreshes still run on demand and on any anchor change.
func (c *Client) ListingDue(ctx context.Context, s Scope) (bool, error) {
	cache := c.listed
	if cache == nil || cache.scope != s || cache.anchor != c.pinned.Scopes[s] || cache.count >= 4096 {
		return false, nil
	}
	cache.ticks++
	if cache.ticks < 10 {
		return false, nil
	}
	cache.ticks = 0
	names, err := c.remote.List(ctx, inbox(cache.anchor))
	if errors.Is(err, ErrLimit) {
		return true, nil
	}
	return len(names) != cache.count, err
}
