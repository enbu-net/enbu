package next

import (
	"context"
	"encoding/hex"
	"errors"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"

	wire "github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func clearEdits(edits []wire.Edit) {
	for i := range edits {
		wipe(edits[i].Value)
	}
}

func (c *Client) clean(q *queued) error {
	clear(q.Draft)
	for _, p := range q.Parts {
		for i := range p.Count {
			if err := c.local.Remove(part(p.Base, i)); err != nil && !errors.Is(err, ErrAbsent) {
				return err
			}
		}
	}
	return nil
}
func (c *Client) sendParts(ctx context.Context, q *queued) error {
	// A confirmed edit already published every part.
	if len(q.Parts) == 0 || q.Confirmed {
		return nil
	}
	draft, err := wire.DecodeChangesPayload(q.Draft, budget())
	if err != nil {
		return err
	}
	defer clearEdits(draft.Edits)
	for i := range draft.Edits {
		value := draft.Edits[i].Value
		if value == nil {
			continue
		}
		if err := copyValue(q.Scope, value, c.local.Read, io.Discard); err != nil {
			return err
		}
	}
	for _, p := range q.Parts {
		for i := range p.Count {
			k := part(p.Base, i)
			b, err := c.local.Read(k)
			if err != nil {
				return err
			}
			if err := put(ctx, c.remote, k, b); err != nil {
				return err
			}
		}
	}
	return nil
}

func (c *Client) verifyNew(ctx context.Context, v *view) error {
	applied := map[wire.StatementID]bool{}
	for _, id := range v.applied {
		applied[id] = true
	}
	bad := map[wire.StatementID]bool{}
	for k, row := range v.live {
		if !applied[k.Commit] || row.Value == nil || bad[k.Commit] {
			continue
		}
		d, _ := descriptor(row.Value)
		if d != nil {
			clear(d.Key)
			if v.hold != nil && v.hold.verified[d.ID] {
				continue
			}
		}
		err := copyValue(v.scope, row.Value, c.reader(ctx), io.Discard)
		switch {
		case err != nil && ctx.Err() == nil && unusable(err):
			bad[k.Commit] = true
		case err != nil:
			return errors.Join(ErrIncomplete, err)
		case d != nil && v.hold != nil:
			v.hold.verified[d.ID] = true
		}
	}
	if len(bad) > 0 {
		return &unusableBodiesError{ids: slices.Collect(maps.Keys(bad))}
	}
	return nil
}

// The plan authenticates a closed interval of ordinals under a single
// stream ID. A zero-based cursor lets even a terabyte file be retired
// without materializing hundreds of thousands of keys at once.
func rangeBase(k string) string {
	if strings.HasPrefix(k, chunkPrefix) && len(k) > 17 {
		return k[:len(k)-17]
	}
	return k
}

func target(s Scope, k string, offset uint64) (string, bool, error) {
	if !strings.HasPrefix(k, chunkPrefix) {
		if !allowedName(s, k) || offset != 0 {
			return "", false, ErrInvalid
		}
		return k, true, nil
	}
	base := rangeBase(k)
	start := chunkPrefix + scopeName(s) + "-"
	if len(base) != len(start)+64 || !strings.HasPrefix(base, start) || len(k) != len(base)+17 {
		return "", false, ErrInvalid
	}
	if _, err := hex.DecodeString(base[len(start):]); err != nil {
		return "", false, ErrInvalid
	}
	n, err := strconv.ParseUint(k[len(base)+1:], 16, 64)
	if err != nil || offset >= n || n > partCount(^uint64(0)) || part(base, n) != k {
		return "", false, ErrInvalid
	}
	return part(base, offset), offset == n-1, nil
}

type retirementBatch interface {
	DeleteRetired(ctx context.Context, names []string) error
}

func (c *Client) deleteEntries(ctx context.Context, cur *cursor, p *page, keep map[string]bool, limit int) (int, error) {
	if bulk, ok := c.remote.(retirementBatch); ok && limit > 1 {
		return c.batchEntries(ctx, bulk, cur, p, keep, limit)
	}
	n := 0
	for {
		if err := c.skipRetained(cur, p, keep); err != nil {
			return n, err
		}
		if cur.Offset == len(p.Names) {
			return n, nil
		}
		if n == limit {
			return n, ErrPending
		}
		name, err := advanceEntry(cur, p)
		if err != nil {
			return n, err
		}
		if err := c.remote.Delete(ctx, name); err != nil && !errors.Is(err, ErrAbsent) {
			return n, err
		}
		n++
	}
}

// An edit can refer again to a stream which an earlier plan retired but no
// sweep has reached. Leave such an entry to the plan of the checkpoint that
// eventually drops it. An open inbox or a current root in a signed plan is
// a contradiction and still stops the sweep.
func (c *Client) skipRetained(cur *cursor, p *page, keep map[string]bool) error {
	for ; cur.Offset < len(p.Names); cur.Offset++ {
		k := p.Names[cur.Offset]
		if strings.HasPrefix(k, inbox(c.pinned.Scopes[p.Scope])) {
			return ErrDenied
		}
		if strings.HasPrefix(k, snapshotPrefix) {
			for _, id := range c.pinned.Scopes {
				if k == objectKey(snapshotPrefix, id) {
					return ErrDenied
				}
			}
		}
		if !keep[rangeBase(k)] {
			return nil
		}
		cur.Chunk = 0
	}
	return nil
}

func advanceEntry(cur *cursor, p *page) (string, error) {
	name, last, err := target(p.Scope, p.Names[cur.Offset], cur.Chunk)
	if err != nil {
		return "", err
	}
	cur.Chunk++
	if last {
		cur.Offset++
		cur.Chunk = 0
	}
	return name, nil
}

// A partial response never advances a durable cursor. Every key still
// passes the same validation as the single-delete transport.
func (c *Client) batchEntries(ctx context.Context, bulk retirementBatch, cur *cursor, p *page, keep map[string]bool, limit int) (int, error) {
	n := 0
	for n < limit {
		size := min(limit-n, 512)
		keys := make([]string, 0, size)
		next := *cur
		for len(keys) < size {
			if err := c.skipRetained(&next, p, keep); err != nil {
				return n, err
			}
			if next.Offset == len(p.Names) {
				break
			}
			name, err := advanceEntry(&next, p)
			if err != nil {
				return n, err
			}
			keys = append(keys, name)
		}
		if len(keys) > 0 {
			if err := bulk.DeleteRetired(ctx, keys); err != nil {
				return n, err
			}
		}
		*cur = next
		n += len(keys)
		if cur.Offset == len(p.Names) {
			return n, nil
		}
	}
	return n, ErrPending
}
