package next

import (
	"bytes"
	"context"
	"errors"

	"github.com/enbu-net/enbu/pkg/artifact"
	wire "github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

type Role string

const (
	Reader   Role = "reader"
	Writer   Role = "writer"
	Owner    Role = "owner"
	Recovery Role = "recovery"
)

const (
	snapshotPrefix = "s-"
	accessPrefix   = "a-"
	chunkPrefix    = "b-"
	changesPrefix  = "e-"
	planPrefix     = "g-"
)

type member struct {
	_     struct{} `cbor:",toarray"`
	Card  *wire.DeviceCard
	Role  Role
	Label string
}

// A new access object is issued only when the audience or its rights
// change. A normal cut never republishes device cards or their envelopes.
type access struct {
	_      struct{} `cbor:",toarray"`
	Wraps  map[DeviceID][]byte
	Roster []byte
}

type sealedSnapshot struct {
	_      struct{} `cbor:",toarray"`
	Access ID
	Data   []byte
}

type snapshot struct {
	_        struct{} `cbor:",toarray"`
	Scope    Scope
	Label    string
	Archived bool
	Inline   []byte
	Depth    int
	Pages    map[string][]ID
	Receipts []*receipt
	Closed   []ID
	Refused  []ID
	Rotation rotation
	History  map[wire.ArtifactID]*prior
}

type view struct {
	scope           Scope
	anchor          ID
	access          ID
	key             []byte
	members         map[DeviceID]*member
	names           map[wire.ArtifactID]string
	live            map[wire.VersionID]*wire.SnapshotCandidate
	known           map[wire.VersionID]bool
	snap            snapshot
	applied         []wire.StatementID
	retired         []string
	pending         int
	invalid         int
	past            map[wire.VersionID]*wire.SnapshotCandidate
	parents         map[wire.VersionID]wire.VersionID
	wanted          map[wire.VersionID]bool
	cachedPages     map[ID]ID
	partial         bool
	rightsOnly      bool
	closeAdmissions bool
	done            []ID
	withheld        []Withheld
	hold            *holding
	entries         int
}

func emptyView(s Scope) *view {
	return &view{scope: s, members: map[DeviceID]*member{}, names: map[wire.ArtifactID]string{},
		live: map[wire.VersionID]*wire.SnapshotCandidate{}, known: map[wire.VersionID]bool{}, snap: snapshot{Scope: s}}
}

func budget() wire.PayloadBudget { return wire.PayloadBudget{MaxBytes: maxFrame, MaxItems: 1 << 20} }

func (c *Client) readSnapshot(ctx context.Context, s Scope) (*view, error) {
	v, err := c.readRoot(ctx, s)
	if err != nil {
		return nil, err
	}
	if err = c.loadPages(ctx, v, ""); err != nil {
		v.close()
		return nil, err
	}
	return v, nil
}

func (c *Client) readRoot(ctx context.Context, s Scope) (*view, error) {
	v := emptyView(s)
	v.anchor = c.pinned.Scopes[s]
	if v.anchor == (ID{}) {
		return nil, ErrMissing
	}
	b, err := readID(ctx, c.remote, snapshotPrefix, v.anchor)
	if err != nil {
		return nil, err
	}
	var box sealedSnapshot
	if artifact.DecodeBounded(b, &box, MaxObject) != nil {
		return nil, ErrInvalid
	}
	v.access = box.Access
	if err := c.readAccess(ctx, v); err != nil {
		clear(v.key)
		return nil, err
	}
	if err := v.unpack(box.Data); err != nil {
		v.close()
		return nil, err
	}
	c.trackProtection(v)
	return v, nil
}

func (v *view) unpack(enc []byte) error {
	raw, err := crypt(v.key, enc, associated(v.scope, "snapshot"), false)
	if err != nil {
		return err
	}
	defer clear(raw)
	if artifact.DecodeBounded(raw, &v.snap, maxFrame) != nil || !validName(v.snap.Label) || v.snap.Scope != v.scope || len(v.snap.Receipts) > receiptWindow || len(v.snap.Closed) > closedAnchors || len(v.snap.Refused) > refusedEdits {
		return ErrInvalid
	}
	for _, r := range v.snap.Receipts {
		if r == nil || r.Anchor == (ID{}) || len(r.Pages) > 0 && len(r.Key) != 32 {
			return ErrInvalid
		}
	}
	if !v.snap.Rotation.valid() {
		return ErrInvalid
	}
	if err := v.checkHistory(); err != nil {
		return err
	}
	if v.snap.Depth < 0 || v.snap.Depth > routeLen {
		return ErrInvalid
	}
	if v.snap.Depth == 0 {
		if len(v.snap.Pages) > 0 {
			return ErrInvalid
		}
		defer clear(v.snap.Inline)
		return v.unpackLeaf("", v.snap.Inline)
	}
	if len(v.snap.Inline) > 0 || len(v.snap.Pages) == 0 {
		return ErrInvalid
	}
	for k, refs := range v.snap.Pages {
		if len(k) != v.snap.Depth || len(refs) == 0 {
			return ErrInvalid
		}
	}
	return nil
}

func (v *view) unpackLeaf(bucket string, raw []byte) error {
	var leaf indexLeaf
	if artifact.DecodeBounded(raw, &leaf, maxFrame) != nil {
		return ErrInvalid
	}
	cs, err := wire.DecodeSnapshot(leaf.Rows, budget())
	clear(leaf.Rows)
	if err != nil {
		return err
	}
	for i := range cs {
		x := &cs[i]
		if v.known[x.Version] || bucket != "" && v.route(x.Version.Artifact)[:len(bucket)] != bucket {
			return ErrInvalid
		}
		name := leaf.Deleted[x.Version.Artifact]
		if x.Value != nil {
			if d, err := descriptor(x.Value); d != nil {
				clear(d.Key)
				if d.Generation > v.snap.Rotation.Generation || (!v.snap.Rotation.Active && d.Generation < v.snap.Rotation.Minimum) {
					return ErrInvalid
				}
			} else if !errors.Is(err, errInline) {
				return err
			}
			name = x.Value.Metadata.Name
		}
		if !validFile(name) || fileID(v.scope, name) != x.Version.Artifact || x.Previous != nil {
			return ErrInvalid
		}
		v.names[x.Version.Artifact] = name
		v.live[x.Version], v.known[x.Version] = x, true
	}
	return nil
}

func (c *Client) writeSnapshot(ctx context.Context, h *control, v *view) error {
	if v.partial || !v.snap.Rotation.valid() {
		return ErrInvalid
	}
	if v.access == (ID{}) {
		v.cachedPages = nil
		if err := c.writeAccess(ctx, h, v); err != nil {
			return err
		}
	} else if v.rightsOnly {
		if err := c.writeRights(ctx, v); err != nil {
			return err
		}
	}
	if err := c.writePages(ctx, v); err != nil {
		return err
	}
	defer clear(v.snap.Inline)
	b, err := artifact.EncodeBounded(&v.snap, maxFrame)
	if err != nil {
		return err
	}
	defer clear(b)
	enc, err := crypt(v.key, b, associated(v.scope, "snapshot"), true)
	if err != nil {
		return err
	}
	out, err := artifact.EncodeBounded(&sealedSnapshot{Access: v.access, Data: enc}, MaxObject)
	if err != nil {
		return err
	}
	h.Scopes[v.scope] = hash(out)
	return put(ctx, c.remote, objectKey(snapshotPrefix, h.Scopes[v.scope]), out)
}

func (v *view) close() {
	for _, r := range v.snap.Receipts {
		if r != nil {
			clear(r.Key)
		}
	}
	clear(v.key)
	for _, x := range v.snap.History {
		if x != nil {
			clear(x.Row)
		}
	}
	for _, x := range v.past {
		wipe(x.Value)
	}
	for _, x := range v.live {
		wipe(x.Value)
	}
}

func (v *view) canWrite(id DeviceID) bool {
	return !v.snap.Archived && v.writer(id)
}
func (v *view) writer(id DeviceID) bool {
	m := v.members[id]
	return m != nil && (m.Role == Owner || m.Role == Writer)
}

func order(a, b wire.VersionID) int {
	if x := bytes.Compare(a.Artifact[:], b.Artifact[:]); x != 0 {
		return x
	}
	return bytes.Compare(a.Commit[:], b.Commit[:])
}
