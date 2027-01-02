package next

import (
	"context"
	"encoding/hex"
	"errors"
	"slices"
	"strings"

	"github.com/enbu-net/enbu/pkg/artifact"
	wire "github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

type publication struct {
	_       struct{} `cbor:",toarray"`
	Record  []byte
	Changes []byte
}

func inbox(a ID) string { return changesPrefix + hex.EncodeToString(a[:16]) + "-" }
func anchor(a ID) wire.RecordRef {
	return wire.RecordRef{Statement: wire.StatementID(a), Object: wire.ObjectID(a)}
}

func (c *Client) decode(v *view, key string, raw []byte) (*change, error) {
	var p publication
	if artifact.DecodeBounded(raw, &p, MaxObject) != nil {
		return nil, ErrInvalid
	}
	u, err := wire.DecodeCommit(p.Record, maxFrame)
	if err != nil {
		return nil, ErrInvalid
	}
	h := &u.Commit
	if h.Workspace != workspace(c.Genesis()) ||
		h.Scope != v.scope || h.Anchor != anchor(v.anchor) || ID(h.Changes) != hash(p.Changes) || !v.canWrite(h.Author) {
		return nil, ErrInvalid
	}
	if wire.VerifyStatementSignature(wire.CommitStatement, u.Body, u.Signature, v.members[h.Author].Card, maxFrame) != nil {
		return nil, ErrInvalid
	}
	b, err := crypt(v.key, p.Changes, associated(v.scope, "changes"), false)
	if err != nil {
		return nil, err
	}
	defer clear(b)
	ch, err := wire.DecodeChangesPayload(b, budget())
	if err != nil || ch.ObservedAnchor != h.Anchor || ch.Origin != nil {
		return nil, ErrInvalid
	}
	if key != entryKey(v.anchor, v.editRoute(ch.Edits), ID(u.Ref.Statement)) {
		clearEdits(ch.Edits)
		return nil, ErrInvalid
	}
	for i := range ch.Edits {
		e := &ch.Edits[i]
		if e.Create != nil || e.Base != nil && (e.Value != nil || len(e.Observed) != 1 || *e.Base != e.Observed[0]) {
			clearEdits(ch.Edits)
			return nil, ErrInvalid
		}
		// Only replay derives annotations. A sender never supplies any.
		if e.Value != nil && len(e.Value.Metadata.Annotations)+len(e.Value.Metadata.Tags) != 0 {
			clearEdits(ch.Edits)
			return nil, ErrInvalid
		}
	}
	return &change{id: u.Ref.Statement, author: h.Author, edits: ch.Edits, key: key}, nil
}

func (c *Client) fetchChange(ctx context.Context, v *view, key string) (*change, error) {
	raw, err := c.remote.Get(ctx, key)
	if err != nil {
		return nil, err
	}
	x, err := c.decode(v, key, raw)
	if err != nil {
		return nil, err
	}
	for i := range x.edits {
		if err := checkStream(v.scope, x.author, v.snap.Rotation.Generation, x.edits[i].Value); err != nil {
			x.wipe()
			return nil, err
		}
	}
	return x, nil
}

func (c *Client) readView(ctx context.Context, s Scope) (*view, error) {
	v, err := c.readSnapshot(ctx, s)
	if err != nil {
		return nil, err
	}
	if err := c.readInbox(ctx, v); err != nil {
		v.close()
		return nil, err
	}
	return v, nil
}

func (c *Client) replayGroup(ctx context.Context, v *view, names []string) error {
	prefix := inbox(v.anchor)
	names = slices.Compact(names)
	v.entries += len(names)
	xs := make([]*change, 0, len(names))
	for _, k := range names {
		if !strings.HasPrefix(k, prefix) || len(k) != len(prefix)+68 {
			v.quarantine(k)
			continue
		}
		x, err := c.fetchChange(ctx, v, k)
		switch {
		case errors.Is(err, ErrInvalid), errors.Is(err, ErrLimit):
			v.quarantine(k)
		case err != nil:
			for _, old := range xs {
				old.wipe()
			}
			return err
		case v.hold != nil && v.hold.skip[x.id]:
			v.withhold(x, true)
		default:
			xs = append(xs, x)
		}
	}
	v.replay(xs)
	return nil
}

type Status struct {
	Anchor     ID
	Label      string
	Archived   bool
	Labels     map[DeviceID]string
	Scope      Scope
	Files      []File
	Members    map[DeviceID]Role
	Applied    int
	Waiting    int
	Invalid    int
	Withheld   []Withheld
	Rewriting  int
	Protection Protection
}

// Describe lists environments without downloading file pages or inboxes.
func (c *Client) Describe(ctx context.Context, s Scope) (*Status, error) {
	if err := c.refresh(ctx); err != nil {
		return nil, err
	}
	v, err := c.readRoot(ctx, s)
	if err != nil {
		return nil, err
	}
	defer v.close()
	return &Status{Scope: s, Label: v.snap.Label, Archived: v.snap.Archived, Anchor: v.anchor, Members: map[DeviceID]Role{c.id: v.members[c.id].Role}}, nil
}

func (c *Client) Sync(ctx context.Context, s Scope) (*Status, error) {
	if err := c.refresh(ctx); err != nil {
		return nil, err
	}
	v, err := c.readView(ctx, s)
	if err != nil {
		return nil, err
	}
	defer v.close()
	if err := c.acknowledge(ctx, v); err != nil {
		return nil, err
	}
	n, err := c.resubmit(ctx, v)
	if err != nil && (n == 0 || errors.Is(err, ErrFork) || ctx.Err() != nil) {
		return nil, err
	}
	if n == 0 {
		return v.status(), nil
	}
	// A failed delivery stays queued for an automatic retry. Report the
	// state which is actually visible now.
	fresh, err := c.readView(ctx, s)
	if err != nil {
		return nil, err
	}
	defer fresh.close()
	return fresh.status(), nil
}

func (v *view) status() *Status {
	files, protection := v.files()
	status := &Status{Anchor: v.anchor, Label: v.snap.Label, Archived: v.snap.Archived, Labels: map[DeviceID]string{}, Scope: v.scope, Files: files, Members: map[DeviceID]Role{}, Applied: len(v.applied), Waiting: v.pending, Invalid: v.invalid, Withheld: v.withheld, Protection: protection}
	status.Rewriting = status.Protection.Active
	for id, m := range v.members {
		status.Members[id] = m.Role
		status.Labels[id] = m.Label
	}
	return status
}

func (c *Client) Read(ctx context.Context, s Scope, name string, version ID) ([]byte, error) {
	if err := c.refresh(ctx); err != nil {
		return nil, err
	}
	v, err := c.fileView(ctx, s, name)
	if err != nil {
		return nil, err
	}
	defer v.close()
	return c.readFile(ctx, v, name, version)
}

func (c *Client) readFile(ctx context.Context, v *view, name string, version ID) ([]byte, error) {
	value, err := v.choose(name, version)
	if err != nil {
		return nil, err
	}
	return readAll(v.scope, value, c.reader(ctx))
}
func (v *view) choose(name string, version ID) (*wire.ArtifactValue, error) {
	heads := v.heads(name)
	if len(heads) == 0 {
		return nil, ErrMissing
	}
	if version == (ID{}) {
		if len(heads) != 1 {
			return nil, ErrConflict
		}
		version = ID(heads[0].Commit)
	}
	k := wire.VersionID{Artifact: fileID(v.scope, name), Commit: wire.StatementID(version)}
	x := v.live[k]
	if x == nil || v.names[k.Artifact] != name {
		return nil, ErrMissing
	}
	return x.Value, nil
}
