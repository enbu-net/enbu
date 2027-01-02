package next

import (
	"context"
	"crypto/rand"
	"slices"

	envelope "github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	wire "github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func (v *view) add(card *wire.DeviceCard, role Role) error {
	id, err := cardID(card)
	if err != nil {
		return err
	}
	for other, m := range v.members {
		if other != id && (card.Key.Equal(m.Card.Key) || card.Recipient == m.Card.Recipient) {
			return ErrDenied
		}
	}
	v.members[id] = &member{Card: card, Role: role}
	return nil
}

func (v *view) validateMembers(h *control) error {
	codes := make(map[string]bool, len(v.members))
	owners, recovery := 0, 0
	for id, m := range v.members {
		if m == nil || m.Label != "" && !validName(m.Label) {
			return ErrInvalid
		}
		who, err := cardID(m.Card)
		if err != nil || id != who {
			return ErrInvalid
		}
		key := string(m.Card.Key.DeviceID())
		if codes[key] || codes[m.Card.Recipient] {
			return ErrInvalid
		}
		codes[key], codes[m.Card.Recipient] = true, true
		switch m.Role {
		case Owner:
			if !same(h.Owner, m.Card) {
				return ErrDenied
			}
			owners++
		case Recovery:
			if !h.recovery(m.Card) {
				return ErrDenied
			}
			recovery++
		case Writer, Reader:
		default:
			return ErrInvalid
		}
	}
	if owners != 1 || len(h.Guardians) != recovery {
		return ErrDenied
	}
	return nil
}

func (c *Client) writeAccess(ctx context.Context, h *control, v *view) error {
	if err := v.add(h.Owner, Owner); err != nil {
		return err
	}
	for _, g := range h.Guardians {
		if err := v.add(g, Recovery); err != nil {
			return err
		}
	}
	if err := v.validateMembers(h); err != nil {
		return err
	}
	clear(v.key)
	v.key = make([]byte, 32)
	rand.Read(v.key)
	a := access{Wraps: map[DeviceID][]byte{}}
	var err error
	for id, m := range v.members {
		if err := ctx.Err(); err != nil {
			return err
		}
		a.Wraps[id], err = envelope.EncryptForPublicKeys(v.key, []string{m.Card.Recipient})
		if err != nil {
			return err
		}
	}
	return c.storeRoster(ctx, v, &a)
}

// Only a reader/writer change may use the existing key. Reuse the
// authenticated envelopes and unchanged pages, never a removed member's
// access. Keep the old access identity until the new roster is sealed.
func (c *Client) writeRights(ctx context.Context, v *view) error {
	raw, err := readID(ctx, c.remote, accessPrefix, v.access)
	if err != nil {
		return err
	}
	var a access
	if artifact.DecodeBounded(raw, &a, maxFrame) != nil || len(a.Wraps) != len(v.members) {
		return ErrInvalid
	}
	for id := range v.members {
		if len(a.Wraps[id]) == 0 {
			return ErrInvalid
		}
	}
	v.retired = append(v.retired, objectKey(accessPrefix, v.access))
	return c.storeRoster(ctx, v, &a)
}

func (c *Client) storeRoster(ctx context.Context, v *view, a *access) error {
	raw, err := artifact.EncodeBounded(v.members, maxFrame)
	if err != nil {
		return err
	}
	defer clear(raw)
	a.Roster, err = crypt(v.key, raw, associated(v.scope, "roster"), true)
	if err != nil {
		return err
	}
	rawAccess, err := artifact.EncodeBounded(a, maxFrame)
	if err != nil {
		return err
	}
	v.access = hash(rawAccess)
	return put(ctx, c.remote, objectKey(accessPrefix, v.access), rawAccess)
}

// Keep only the most recent validated roster and this device's sealed
// envelope in memory. Membership and owner changes invalidate it. A
// mutable view gets its own member records. No decrypted group key stays
// in the cache, even between adjacent syncs.
type rosterCache struct {
	scope     Scope
	access    ID
	owner     *wire.DeviceCard
	guardians []*wire.DeviceCard
	members   map[DeviceID]*member
	wrap      []byte
}

func cloneMembers(src map[DeviceID]*member) map[DeviceID]*member {
	out := make(map[DeviceID]*member, len(src))
	for id, m := range src {
		copyMember := *m
		out[id] = &copyMember
	}
	return out
}

func (c *Client) readAccess(ctx context.Context, v *view) error {
	cached := c.roster
	if cached != nil && cached.scope == v.scope && cached.access == v.access &&
		same(cached.owner, c.pinned.Owner) && slices.EqualFunc(cached.guardians, c.pinned.Guardians, same) {
		var err error
		v.key, err = envelope.Decrypt(cached.wrap, c.keys.Identity)
		if err != nil {
			return ErrInvalid
		}
		v.members = cloneMembers(cached.members)
		return nil
	}
	c.roster = nil
	return c.loadAccess(ctx, v)
}

func (c *Client) loadAccess(ctx context.Context, v *view) error {
	// Cache ciphertext only, indexed by scope and always authenticated
	// against the signed snapshot. Rotation replaces the previous entry.
	name := "cache-" + scopeName(v.scope)
	raw, err := c.local.Read(name)
	fresh := err != nil || hash(raw) != v.access
	if fresh {
		raw, err = readID(ctx, c.remote, accessPrefix, v.access)
	}
	if err != nil {
		return err
	}
	var a access
	if artifact.DecodeBounded(raw, &a, maxFrame) != nil {
		return ErrInvalid
	}
	wrapped, ok := a.Wraps[c.id]
	if !ok {
		_ = c.local.Remove(name)
		return ErrDenied
	}
	v.key, err = envelope.Decrypt(wrapped, c.keys.Identity)
	if err != nil {
		return ErrInvalid
	}
	data, err := crypt(v.key, a.Roster, associated(v.scope, "roster"), false)
	if err != nil {
		return err
	}
	defer clear(data)
	if artifact.DecodeBounded(data, &v.members, maxFrame) != nil || len(v.members) != len(a.Wraps) {
		return ErrInvalid
	}
	for id := range a.Wraps {
		if v.members[id] == nil {
			return ErrInvalid
		}
	}
	if err := v.validateMembers(c.pinned); err != nil {
		return err
	}
	c.roster = &rosterCache{v.scope, v.access, c.pinned.Owner, c.pinned.Guardians, cloneMembers(v.members), wrapped}
	if fresh {
		_ = c.local.Write(name, raw)
	}
	return nil
}
