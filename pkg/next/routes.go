package next

import (
	"context"
	"errors"
	"slices"
	"strings"
)

func entryKey(a ID, route string, id ID) string {
	return objectKey(inbox(a)+route+"-", id)
}

// Prefix partitions have disjoint dependency graphs except for atomic
// multi-file commits. Seeing even one of those requires the complete view.
func (c *Client) fileView(ctx context.Context, s Scope, name string) (*view, error) {
	a := c.pinned.Scopes[s]
	if a == (ID{}) {
		return nil, ErrMissing
	}
	batches, err := c.remote.List(ctx, inbox(a)+batchRoute+"-")
	if errors.Is(err, ErrLimit) || len(batches) > 0 {
		return c.readView(ctx, s)
	}
	if err != nil {
		return nil, err
	}
	v, err := c.readRoot(ctx, s)
	if err != nil {
		return nil, err
	}
	v.partial = true
	route := v.route(fileID(s, name))
	if err = c.loadPages(ctx, v, route); err == nil {
		err = c.readPartition(ctx, v, route)
	}
	if err != nil {
		v.close()
		return nil, err
	}
	return v, nil
}

func (c *Client) readPartition(ctx context.Context, v *view, route string) error {
	names, err := c.collect(ctx, inbox(v.anchor)+route+"-")
	if err != nil {
		return err
	}
	slices.Sort(names)
	return c.replayGroup(ctx, v, names)
}

// List budgets bound each request, not the age of an inbox. A hot
// partition can be split again on the statement digest.
func (c *Client) collect(ctx context.Context, p string) ([]string, error) {
	// A complete key is inbox + route + "-" + statement digest. Never
	// fan out over hex digits at the separator, even for a single hot file.
	routeEnd := len(inbox(ID{})) + routeLen
	if len(p) == routeEnd {
		p += "-"
	}
	keys, err := c.remote.List(ctx, p)
	if !errors.Is(err, ErrLimit) || len(p) >= routeEnd+1+2*len(ID{}) {
		return keys, err
	}
	var out []string
	for _, r := range "0123456789abcdef" {
		sub, e := c.collect(ctx, p+string(r))
		if e != nil {
			return nil, e
		}
		out = append(out, sub...)
	}
	if len(out) == 0 {
		return nil, ErrIncomplete
	}
	return out, nil
}

func (c *Client) readInbox(ctx context.Context, v *view) error {
	p := inbox(v.anchor)
	names, err := c.remote.List(ctx, p)
	if errors.Is(err, ErrLimit) {
		return c.readLargeInbox(ctx, v)
	}
	if err != nil {
		return err
	}
	slices.Sort(names)
	return c.replayGroup(ctx, v, names)
}

func (c *Client) readLargeInbox(ctx context.Context, v *view) error {
	p := inbox(v.anchor)
	batches, err := c.collect(ctx, p+batchRoute+"-")
	if err != nil {
		return err
	}
	all := batches
	seen := len(batches) > 0
	for _, r := range "0123456789abcdef" {
		names, e := c.collect(ctx, p+string(r))
		if e != nil {
			return e
		}
		seen = seen || len(names) > 0
		if len(batches) > 0 {
			all = append(all, names...)
			continue
		}
		slices.Sort(names)
		// Never split the dependency chain for a single partition.
		for len(names) > 0 {
			n := min(len(names), 4096)
			if n < len(names) && len(names[n-1]) >= len(p)+routeLen {
				key := names[n-1][:len(p)+routeLen]
				for n < len(names) && strings.HasPrefix(names[n], key) {
					n++
				}
			}
			if e = c.replayGroup(ctx, v, names[:n]); e != nil {
				return e
			}
			names = names[n:]
		}
	}
	if !seen {
		return ErrIncomplete
	}
	if len(all) == 0 {
		return nil
	}
	slices.Sort(all)
	return c.replayGroup(ctx, v, all)
}
