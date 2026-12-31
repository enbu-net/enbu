package next

import (
	"bytes"
	"context"
	"errors"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	wire "github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

type queued struct {
	_         struct{} `cbor:",toarray"`
	Scope     Scope
	Anchor    ID
	Access    ID
	ID        ID
	Parts     []*extent
	Raw       []byte
	Draft     []byte
	Sent      bool
	Attempted bool
	Route     string
	// Confirmed edits keep their permission to be sent again after an
	// environment closed without them, even while a retry is offline.
	Confirmed bool
}

// Edit names the token the caller actually saw. Empty means creation.
// A conflict always requires Resolve as well as the complete current token.
type Edit struct {
	// Anchor binds a reviewed audience to this write. The zero value
	// selects current membership for a non-interactive writer.
	Anchor   ID
	Name     string
	Data     []byte
	Delete   bool
	Recycle  bool
	Expected string
	Resolve  bool
	// Reuse is the reviewed token of a deleted destination name, for a
	// rename or a copy. Without it, only an unused name is accepted.
	Reuse string
}

func (v *view) validateEdits(edits []Edit) error {
	if len(edits) == 0 {
		return ErrInvalid
	}
	seen := map[string]bool{}

	for _, e := range edits {
		if e.Anchor != (ID{}) && e.Anchor != v.anchor {
			return ErrLate
		}
		if !validFile(e.Name) || seen[e.Name] || e.Delete && e.Data != nil {
			return ErrInvalid
		}
		seen[e.Name] = true
		heads := v.heads(e.Name)
		if token(heads) != e.Expected || len(heads) > 1 && !e.Resolve {
			return ErrConflict
		}
		if e.Delete && len(heads) == 0 {
			return ErrMissing
		}

	}
	return nil
}

// Stage persists all bytes before the first remote write. A newly arrived
// edit after this read is concurrent and will remain a separate candidate.
func (c *Client) Stage(ctx context.Context, s Scope, edits []Edit) (ID, error) {
	if err := c.refresh(ctx); err != nil {
		return ID{}, err
	}
	var v *view
	var err error
	if len(edits) == 1 {
		v, err = c.fileView(ctx, s, edits[0].Name)
	} else {
		v, err = c.readView(ctx, s)
	}
	if err != nil {
		return ID{}, err
	}
	defer v.close()
	if !v.canWrite(c.id) {
		return ID{}, ErrDenied
	}
	if err := c.acknowledge(ctx, v); err != nil {
		return ID{}, err
	}
	if err := v.validateEdits(edits); err != nil {
		return ID{}, err
	}
	q := &queued{Scope: s, Anchor: v.anchor, Access: v.access}
	if err := c.prepare(ctx, v, q, edits); err != nil {
		return ID{}, errors.Join(err, c.clean(q))
	}
	st := c.state
	st.Outbox = append(slices.Clone(st.Outbox), q)
	if err := c.save(&st); err != nil {
		return ID{}, errors.Join(err, c.rollbackStage(q))
	}
	return q.ID, nil
}

// An atomic replacement may report a durability failure after rename.
// Only remove staged parts after verifying that the on-disk journal
// does not contain their draft. An unreadable journal is inconclusive.
func (c *Client) rollbackStage(q *queued) error {
	var disk journal
	if err := c.readLocal(journalName, journalDomain, &disk); err != nil {
		return err
	}
	if disk.Device != c.id || disk.Genesis != c.Genesis() || !bytes.Equal(disk.Head, c.state.Head) {
		return ErrFork
	}
	for _, other := range disk.Outbox {
		if other.ID == q.ID {
			// Preserve the paused draft across subsequent writes even
			// if the client stays open after the durability error.
			c.state.Outbox = disk.Outbox
			return nil
		}
	}
	return c.clean(q)
}

func (c *Client) prepare(ctx context.Context, v *view, q *queued, edits []Edit) error {
	a := anchor(v.anchor)
	ch := wire.ChangesPayload{ObservedAnchor: a, Edits: make([]wire.Edit, len(edits))}
	defer clearEdits(ch.Edits)
	for i, e := range edits {
		dst := &ch.Edits[i]
		dst.Artifact = fileID(v.scope, e.Name)
		dst.Observed = v.heads(e.Name)
		if e.Delete && e.Recycle && len(dst.Observed) == 1 {
			dst.Base = &dst.Observed[0]
		}
		if !e.Delete {
			x, err := c.stageValue(ctx, v, e.Name, e.Data, q)
			if err != nil {
				return err
			}
			dst.Value = x

		}
	}
	return c.sealChange(v, q, &ch)
}
func (c *Client) sealChange(v *view, q *queued, ch *wire.ChangesPayload) error {
	a := anchor(v.anchor)
	draft, err := wire.EncodeChangesPayload(ch, budget())
	if err != nil {
		return err
	}
	q.Draft = draft
	q.Route = v.editRoute(ch.Edits)
	data, err := crypt(v.key, draft, associated(v.scope, "changes"), true)
	if err != nil {
		return err
	}
	body, id, err := wire.EncodeCommitBody(workspace(c.Genesis()), v.scope, a, c.id, wire.ObjectID(hash(data)), maxFrame)
	if err != nil {
		return err
	}
	sig, err := wire.SignStatement(wire.CommitStatement, body, c.card, c.keys.Signer, maxFrame)
	if err != nil {
		return err
	}
	raw, _, err := wire.EncodeCommitEnvelope(body, sig, maxFrame)
	if err != nil {
		return err
	}
	q.ID = ID(id)
	q.Raw, err = artifact.EncodeBounded(&publication{Record: raw, Changes: data}, MaxObject)
	return err
}

func (c *Client) find(id ID) (int, *queued, error) {
	for i, q := range c.state.Outbox {
		if q.ID == id {
			return i, q, nil
		}
	}
	return -1, nil, ErrMissing
}

func (c *Client) markSent(i int, q *queued) error {
	if q.Sent {
		return nil
	}
	sent := *q
	sent.Sent, sent.Confirmed = true, true
	st := c.state
	st.Outbox = slices.Clone(st.Outbox)
	st.Outbox[i] = &sent
	return c.save(&st)
}

// Share returns the pending ID even if publication failed.
func (c *Client) Share(ctx context.Context, s Scope, edits []Edit) (ID, error) {
	id, err := c.Stage(ctx, s, edits)
	if err != nil {
		return ID{}, err
	}
	err = c.Send(ctx, id)
	return c.moved(id), err
}

type Pending struct {
	ID        ID
	Scope     Scope
	Published bool
	Review    bool
}

func (c *Client) Pending() []Pending {
	result := make([]Pending, 0, len(c.state.Outbox))
	for _, q := range c.state.Outbox {
		result = append(result, Pending{ID: q.ID, Scope: q.Scope, Published: q.Sent, Review: c.pinned.Scopes[q.Scope] != q.Anchor})
	}
	return result
}

// Recover reads only a draft the device previously protected for itself.
// It never upgrades the draft to a current edit without explicit review.
func (c *Client) Recover(id ID, name string) ([]byte, error) {
	_, q, err := c.find(id)
	if err != nil {
		return nil, err
	}
	ch, err := wire.DecodeChangesPayload(q.Draft, budget())
	if err != nil {
		return nil, err
	}
	defer clearEdits(ch.Edits)
	for i := range ch.Edits {
		x := ch.Edits[i].Value
		if x != nil && x.Metadata.Name == name {
			return readAll(q.Scope, x, c.local.Read)
		}
	}
	return nil, ErrMissing
}

// Forget only removes the local recovery copy. A published edit remains.
func (c *Client) Forget(id ID) error {
	i, _, err := c.find(id)
	if err != nil {
		return err
	}
	return c.drop(i)
}
