package next

import "context"

// The access object, author, file and random salt fix the stream
// namespace. Ordinary compaction cannot change the authorized audience.
// The signed edit still targets one exact current inbox.
func (c *Client) bindUpload(v *view, u *transfer) (*transfer, error) {
	if v.access != u.Access || u.Stream.Generation != v.snap.Rotation.Generation {
		return nil, ErrLate
	}
	if !v.canWrite(c.id) {
		return nil, ErrDenied
	}
	if v.pending+v.invalid > 0 {
		return nil, ErrIncomplete
	}
	if token(v.heads(u.Name)) != u.Expected {
		return nil, ErrConflict
	}
	current := *u
	current.Anchor = v.anchor
	st := c.state
	st.Upload = &current
	if err := c.save(&st); err != nil {
		return nil, err
	}
	return &current, nil
}

func (c *Client) finalizeUpload(ctx context.Context, v *view, u *transfer) (ID, error) {
	if err := c.refresh(ctx); err != nil {
		return ID{}, err
	}
	if c.pinned.Scopes[u.Scope] == u.Anchor {
		return c.commitUpload(ctx, v, u)
	}
	fresh, err := c.uploadView(ctx, u.Scope, u.Name, u.Move)
	if err != nil {
		return ID{}, err
	}
	defer fresh.close()
	current, err := c.bindUpload(fresh, u)
	if err != nil {
		return ID{}, err
	}
	return c.commitUpload(ctx, fresh, current)
}
