// Package next implements the single-authority profile of the next enbu
// protocol. A Client owns one device journal. Serialize access to that
// journal for the lifetime of a Client, including across processes.
package next

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"

	"filippo.io/age"

	"github.com/enbu-net/enbu/pkg/artifact"
	wire "github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/clock"
	"github.com/enbu-net/enbu/pkg/signing"
)

const (
	MaxObject     = 32 << 20
	journalName   = "journal"
	maxFrame      = MaxObject - 1<<20
	maxJournal    = 96 << 20
	window        = 8
	controlDomain = "enbu.next.control.5"
	journalDomain = "enbu.next.journal.5"
)

var (
	ErrUncertain        = errors.New("publication outcome not yet verified")
	ErrDraftUnavailable = errors.New("draft body no longer available")
	ErrPaused           = errors.New("this file is paused until explicitly sent")
	ErrFull             = errors.New("storage capacity exhausted")
	ErrAbsent           = errors.New("object absent")
	ErrFork             = errors.New("conflicting control record or rollback")
	ErrInvalid          = errors.New("invalid next record")
	ErrDenied           = errors.New("operation not authorized for this device")
	ErrDeletedName      = errors.New("destination name was deleted and needs review before reuse")
	ErrConflict         = errors.New("observed versions changed or resolution required")
	ErrLate             = errors.New("edit needs review under the new scope snapshot")
	ErrPending          = errors.New("an interrupted operation needs retry")
	ErrLimit            = errors.New("operation exceeds work budget")
	ErrIncomplete       = errors.New("incomplete dependencies or invalid records")
	ErrMissing          = errors.New("no such file, scope or queued edit")
)

type ID = wire.Digest
type Scope = wire.ScopeID
type DeviceID = wire.DeviceID

// Remote names are opaque ASCII. Create must be idempotent for identical
// bytes and refuse an occupied name with different bytes. List is by prefix.
type Remote interface {
	Get(ctx context.Context, key string) ([]byte, error)
	Create(ctx context.Context, key string, b []byte) error
	List(ctx context.Context, prefix string) ([]string, error)
	Delete(ctx context.Context, key string) error
}

// Journal atomically replaces one private file. Separate encrypted chunk
// bodies let large interrupted writes survive a restart without a large pin.
type Journal interface {
	Read(key string) ([]byte, error)
	Write(key string, b []byte) error
	Remove(key string) error
}

type Keys struct {
	Identity  age.Identity
	Recipient string
	Signer    signing.Signer
}

type Client struct {
	clock      clock.Clock
	roster     *rosterCache
	listed     *listingCache
	remote     Remote
	local      Journal
	keys       Keys
	card       *wire.DeviceCard
	id         DeviceID
	pinned     *control
	state      journal
	guards     map[Scope]*guard
	schedule   servicePlan
	planDirty  bool
	protecting map[Scope]bool
	withheld   []Withheld
	replaced   map[ID]ID
	searched   map[ID]bool
}

type journal struct {
	_          struct{} `cbor:",toarray"`
	Genesis    ID
	Device     DeviceID
	Head       []byte
	Proposal   []byte
	Outbox     []*queued
	Sweep      cursor
	Upload     *transfer
	Abandoned  []discard
	Rewrite    map[ID]*rewrap
	Completing []ID
	Trail      []ID
	Attempts   []attempt
}

type signed struct {
	_    struct{} `cbor:",toarray"`
	Body []byte
	Sig  []byte
}

func hash(b []byte) ID                      { return sha256.Sum256(b) }
func hexID[T ~[32]byte](id T) string        { return hex.EncodeToString(id[:]) }
func scopeName(s Scope) string              { return hex.EncodeToString(s[:]) }
func workspace(h ID) wire.WorkspaceID       { return wire.WorkspaceID(h[:16]) }
func objectKey(prefix string, id ID) string { return prefix + hexID(id) }
func slot(n uint64) string                  { return fmt.Sprintf("r-%020d", n) }

func readID(ctx context.Context, r Remote, prefix string, id ID) ([]byte, error) {
	raw, err := r.Get(ctx, objectKey(prefix, id))
	if err != nil {
		return nil, err
	}
	if len(raw) > MaxObject || hash(raw) != id {
		return nil, ErrInvalid
	}
	return raw, nil
}

// Do not expose a new root until the storage adapter has read its
// dependencies back by exact content ID.
func put(ctx context.Context, r Remote, name string, b []byte) error {
	if len(b) > MaxObject {
		return ErrLimit
	}
	if err := r.Create(ctx, name, b); err != nil {
		return err
	}
	saved, err := r.Get(ctx, name)
	if err != nil {
		return err
	}
	if !bytes.Equal(b, saved) {
		return ErrFork
	}
	return nil
}

func cardID(card *wire.DeviceCard) (DeviceID, error) {
	if card == nil {
		return DeviceID{}, ErrInvalid
	}
	raw, id, err := wire.EncodeDeviceCard(card.Key, card.Recipient, maxFrame)
	if err != nil {
		return DeviceID{}, ErrInvalid
	}
	canonical, _, err := wire.DecodeDeviceCard(raw, maxFrame)
	if err != nil || card.Kind != canonical.Kind || card.Version != canonical.Version {
		return DeviceID{}, ErrInvalid
	}
	return id, nil
}

func device(r Remote, j Journal, k Keys) (*Client, error) {
	if r == nil || j == nil || k.Signer == nil || k.Identity == nil {
		return nil, ErrInvalid
	}
	b, id, err := wire.EncodeDeviceCard(k.Signer.Public(), k.Recipient, maxFrame)
	if err != nil {
		return nil, ErrInvalid
	}
	card, _, err := wire.DecodeDeviceCard(b, maxFrame)
	if err != nil {
		return nil, ErrInvalid
	}
	return &Client{clock: clock.New(), remote: r, local: j, keys: k, card: card, id: id}, nil
}

func (c *Client) Device() DeviceID { return c.id }
func (c *Client) Genesis() ID      { return c.state.Genesis }

func (c *Client) sign(domain string, v any, limit int) ([]byte, error) {
	body, err := artifact.EncodeBounded(v, limit)
	if err != nil {
		return nil, err
	}
	sig, err := c.keys.Signer.Sign(domain, body)
	if err != nil {
		return nil, err
	}
	return artifact.EncodeBounded(&signed{Body: body, Sig: sig}, limit)
}

// Pin must be received independently of storage. It fixes both identity
// and freshness for the join handshake.
type Pin struct {
	Genesis ID     `json:"genesis"`
	Head    ID     `json:"head"`
	Number  uint64 `json:"number"`
	follow  bool
}

func (c *Client) Pin() Pin {
	return Pin{Genesis: c.Genesis(), Head: hash(c.state.Head), Number: c.pinned.Number}
}

// Open is for a journal that has already established trust.
func Open(ctx context.Context, r Remote, j Journal, k Keys, genesis ID) (*Client, error) {
	return openPinned(ctx, r, j, k, Pin{Genesis: genesis})
}

func OpenAt(ctx context.Context, r Remote, j Journal, k Keys, p Pin) (*Client, error) {
	if p.Genesis == (ID{}) || p.Head == (ID{}) {
		return nil, ErrDenied
	}
	return openPinned(ctx, r, j, k, p)
}

func openPinned(ctx context.Context, r Remote, j Journal, k Keys, p Pin) (*Client, error) {
	genesis := p.Genesis
	c, err := device(r, j, k)
	if err != nil {
		return nil, err
	}
	err = c.load(genesis)
	if errors.Is(err, ErrAbsent) {
		if genesis == (ID{}) {
			return nil, ErrDenied
		}
		if p.Head == (ID{}) {
			return nil, ErrFork
		}
		c.state = journal{Genesis: genesis, Device: c.id}
		if err = c.bootstrap(ctx, p); err != nil {
			return nil, err
		}
		return c, nil
	} else if err != nil {
		return nil, err
	}
	if err = c.refreshPinned(ctx, p); err != nil {
		return nil, err
	}
	return c, nil
}

func (c *Client) advance(base *journal, h *control, raw []byte, path []ID) error {
	st := *base
	st.Head, st.Proposal, st.Trail = raw, nil, path
	st.land(h, raw)
	if err := c.finishRewrites(&st); err != nil {
		return err
	}
	c.pinned = h
	return nil
}

func (c *Client) publish(ctx context.Context, h *control) error {
	return c.publishWithWork(ctx, h, nil)
}

func (c *Client) publishWithWork(ctx context.Context, h *control, completed []ID) error {
	if h.Number > 0 && h.Number%blockSize == 0 && len(c.state.Trail) == int(blockSize) && same(h.Owner, c.pinned.Owner) {
		h.Batch = slices.Clone(c.state.Trail)
	}
	raw, err := c.sign(controlDomain, h, maxFrame)
	if err != nil {
		return err
	}
	st := c.state
	if h.Number == 0 {
		st.Genesis = hash(raw)
	}
	if _, err := checkHead(c.pinned, st.Head, raw, st.Genesis); err != nil {
		return err
	}
	st.Proposal = raw
	st.Completing = completed
	if err := c.save(&st); err != nil {
		return err
	}
	return c.publishAttempt(ctx, h, raw)
}

func (c *Client) drop(index int) error {
	st := c.state
	q := st.Outbox[index]
	st.Outbox = slices.Delete(slices.Clone(st.Outbox), index, index+1)
	if err := c.save(&st); err != nil {
		return err
	}
	return c.clean(q)
}
