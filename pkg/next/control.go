package next

import (
	"context"
	"crypto/rand"
	"errors"
	"maps"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	wire "github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/signing"
)

// Signed boundaries preserve the administrative chain. Each scope reference is
// the digest of an independently readable encrypted snapshot. Its change
// closes exactly one inbox. Scope identifiers are never recycled.
type control struct {
	_         struct{} `cbor:",toarray"`
	Format    uint64
	Number    uint64
	Previous  ID
	Owner     *wire.DeviceCard
	Guardians []*wire.DeviceCard
	Scopes    map[Scope]ID
	Plans     []ID
	Batch     []ID
	Admission ID
}

func decodeHead(raw []byte) (*control, error) {
	var v signed
	var h control
	if artifact.DecodeBounded(raw, &v, maxFrame) != nil ||
		artifact.DecodeBounded(v.Body, &h, maxFrame) != nil || h.Format != 5 || h.Admission == (ID{}) ||
		len(h.Scopes) == 0 || h.Number == ^uint64(0) {
		return nil, ErrInvalid
	}
	if len(h.Batch) > 0 && (h.Number == 0 || h.Number%blockSize != 0 || len(h.Batch) != int(blockSize) || h.Batch[blockSize-1] != h.Previous) {
		return nil, ErrInvalid
	}
	if err := h.checkCards(); err != nil {
		return nil, err
	}
	for s, id := range h.Scopes {
		if s == (Scope{}) || id == (ID{}) {
			return nil, ErrInvalid
		}
	}
	return &h, nil
}

func (h *control) recovery(card *wire.DeviceCard) bool {
	return slices.ContainsFunc(h.Guardians, func(g *wire.DeviceCard) bool { return same(g, card) })
}

func (h *control) checkCards() error {
	if len(h.Guardians) > 4 {
		return ErrLimit
	}
	cards := append([]*wire.DeviceCard{h.Owner}, h.Guardians...)
	for i, d := range cards {
		if _, err := cardID(d); err != nil {
			return err
		}
		for _, other := range cards[:i] {
			if d.Key.Equal(other.Key) || d.Recipient == other.Recipient {
				return ErrDenied
			}
		}
	}
	return nil
}

func same(a, b *wire.DeviceCard) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Key.Equal(b.Key) && a.Recipient == b.Recipient
}

func checkHead(old *control, prev, raw []byte, genesis ID) (*control, error) {
	h, err := decodeHead(raw)
	if err != nil {
		return nil, err
	}
	var msg signed
	if artifact.DecodeBounded(raw, &msg, maxFrame) != nil {
		return nil, ErrInvalid
	}
	if old == nil {
		if h.Number != 0 || h.Previous != (ID{}) || hash(raw) != genesis || len(h.Plans) != 0 {
			return nil, ErrFork
		}
	} else if h.Number != old.Number+1 || h.Previous != hash(prev) {
		return nil, ErrFork
	}
	if signing.Verify(h.Owner.Key, controlDomain, msg.Body, msg.Sig) != nil {
		return nil, ErrDenied
	}
	if old != nil {
		if err := succession(old, h); err != nil {
			return nil, err
		}
	}
	return h, nil
}

func succession(old, h *control) error {
	takeover := !same(old.Owner, h.Owner)
	if takeover && (!old.recovery(h.Owner) || len(h.Guardians) != 0) {
		return ErrDenied
	}
	all := takeover || !slices.EqualFunc(old.Guardians, h.Guardians, same)
	if all && len(h.Scopes) != len(old.Scopes) {
		return ErrInvalid
	}
	for s, id := range old.Scopes {
		next, ok := h.Scopes[s]
		if !ok || all && id == next {
			return ErrIncomplete
		}
	}
	return nil
}

type Info struct {
	Genesis   ID
	Number    uint64
	Owner     DeviceID
	Guardians []DeviceID
	Scopes    []Scope
	Pending   int
}

func (c *Client) Info() Info {
	h := c.pinned
	o, _ := cardID(h.Owner)
	g := make([]DeviceID, len(h.Guardians))
	for i, card := range h.Guardians {
		g[i], _ = cardID(card)
	}
	return Info{Genesis: c.Genesis(), Number: h.Number, Owner: o, Guardians: g, Scopes: ordered(h.Scopes), Pending: len(c.state.Outbox)}
}

func ordered[T ~[16]byte | ~[32]byte, V any](m map[T]V) []T {
	return slices.SortedFunc(maps.Keys(m), func(a, b T) int {
		for i := range len(a) {
			if a[i] != b[i] {
				return int(a[i]) - int(b[i])
			}
		}
		return 0
	})
}

// Init creates one registered scope. An interrupted publication is resumed
// by opening the same journal, never by minting a second genesis.
func Init(ctx context.Context, r Remote, j Journal, k Keys) (*Client, error) {
	c, err := device(r, j, k)
	if err != nil {
		return nil, err
	}
	if err := vacant(c.local.Read(journalName)); errors.Is(err, ErrConflict) {
		return c.resumeCreation(ctx)
	} else if err != nil {
		return nil, err
	}
	if err := vacant(r.Get(ctx, slot(0))); err != nil {
		return nil, err
	}
	c.state.Device = c.id
	h := &control{Format: 5, Owner: c.card, Scopes: map[Scope]ID{}}
	rand.Read(h.Admission[:])
	if _, err := c.newScope(ctx, h, "共有"); err != nil {
		return nil, err
	}
	if err := c.publish(ctx, h); err != nil {
		return nil, err
	}
	return c, nil
}

func vacant(_ []byte, err error) error {
	if err == nil {
		return ErrConflict
	}
	if errors.Is(err, ErrAbsent) {
		return nil
	}
	return err
}

func (c *Client) nextHead() *control {
	h := *c.pinned
	h.Number++
	h.Previous = hash(c.state.Head)
	h.Scopes = maps.Clone(h.Scopes)
	h.Plans = nil
	h.Batch = nil
	return &h
}

func (c *Client) newScope(ctx context.Context, h *control, label string) (Scope, error) {
	var s Scope
	rand.Read(s[:])
	if s == (Scope{}) || h.Scopes[s] != (ID{}) {
		return Scope{}, ErrInvalid
	}
	v := emptyView(s)
	defer v.close()
	v.snap.Label = label
	if err := c.writeSnapshot(ctx, h, v); err != nil {
		return Scope{}, err
	}
	return s, nil
}

func (c *Client) NewScope(ctx context.Context) (Scope, error) {
	return c.CreateEnvironment(ctx, "共有")
}
func (c *Client) CreateEnvironment(ctx context.Context, label string) (scope Scope, err error) {
	if !validName(label) {
		return Scope{}, ErrInvalid
	}
	if err := c.admin(ctx); err != nil {
		return Scope{}, err
	}
	st, err := c.beginStage(ctx)
	if err != nil {
		return Scope{}, err
	}
	defer func() { err = errors.Join(err, c.endStage(ctx, st)) }()
	h := c.nextHead()
	scope, err = c.newScope(ctx, h, label)
	if err != nil {
		return Scope{}, err
	}
	return scope, c.publish(ctx, h)
}

func (c *Client) admin(ctx context.Context) error {
	if err := c.refresh(ctx); err != nil {
		return err
	}
	if !same(c.card, c.pinned.Owner) {
		return ErrDenied
	}
	return nil
}
