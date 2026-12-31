package next

import (
	"context"
	"crypto/rand"
	"fmt"
)

// ErrAudience keeps every confirmed part of an interrupted upload. Only a
// retry that names the current anchor approves the changed audience.
var ErrAudience = fmt.Errorf("the audience of an unfinished upload changed: %w", ErrLate)

func (c *Client) resume(v *view, e Edit, move *moveSource) (*transfer, error) {
	if prev := c.state.Upload; prev != nil {
		return c.continueUpload(v, e, move, prev)
	}
	d := c.fresh(v, e.Name)
	d.Sum = hash(nil)
	u := &transfer{Move: move, Scope: v.scope, Anchor: v.anchor, Access: v.access, Name: e.Name, Expected: e.Expected, Stream: d}
	// Only the private journal stores the opening. The descriptor and
	// all published changes carry just its commitment in Salt.
	rand.Read(u.Proof[:])
	d.Salt = commitment(u.Proof)
	d.ID = streamID(v.scope, c.id, e.Name, d.Salt)
	st := c.state
	st.Upload = u
	if err := c.save(&st); err != nil {
		return nil, err
	}
	return u, nil
}

func (c *Client) continueUpload(v *view, e Edit, move *moveSource, prev *transfer) (*transfer, error) {
	switch {
	case !prev.Move.equal(move) || prev.Scope != v.scope || prev.Name != e.Name || prev.Expected != e.Expected:
		return nil, ErrPending
	case prev.Anchor == v.anchor:
		return prev, nil
	case e.Anchor == v.anchor:
		return c.bindUpload(v, prev, true)
	case prev.Access != v.access:
		return nil, ErrAudience
	default:
		return nil, ErrLate
	}
}

// The author, file and random salt fix the stream namespace. Ordinary
// compaction keeps the audience, so it needs no new decision. Any change of
// the roster needs approved, an explicit retry against the current anchor.
//
// Parts survive a removal too: nobody but this device ever held the key of
// an unpublished stream, so its descriptor can join the current generation.
// The signed edit still targets one exact current inbox.
func (c *Client) bindUpload(v *view, u *transfer, approved bool) (*transfer, error) {
	if !v.canWrite(c.id) {
		return nil, ErrDenied
	}
	if v.access != u.Access && !approved {
		return nil, ErrAudience
	}
	if v.pending+v.invalid > 0 {
		return nil, ErrIncomplete
	}
	if token(v.heads(u.Name)) != u.Expected {
		return nil, ErrConflict
	}
	current, stream := *u, *u.Stream
	stream.Generation = v.snap.Rotation.Generation
	current.Anchor, current.Access, current.Stream = v.anchor, v.access, &stream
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
	current, err := c.bindUpload(fresh, u, false)
	if err != nil {
		return ID{}, err
	}
	return c.commitUpload(ctx, fresh, current)
}
