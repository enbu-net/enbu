package next

import (
	"bytes"
	"context"
	"slices"

	envelope "github.com/enbu-net/enbu/pkg/age"
	wire "github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// Request is passed directly to an administrator. The zero scope is
// reserved for the recovery device. An issued request expires on a rights
// change or authority handover and uses a separately confirmed public device fingerprint.
func (c *Client) Request(ctx context.Context, s Scope) ([]byte, error) {
	if err := c.refresh(ctx); err != nil {
		return nil, err
	}
	if s != (Scope{}) && c.pinned.Scopes[s] == (ID{}) {
		return nil, ErrMissing
	}
	digest := c.pinned.Admission
	challenge, err := envelope.EncryptForPublicKeys(digest[:], []string{c.pinned.Owner.Recipient})
	if err != nil {
		return nil, err
	}
	body, _, err := wire.EncodeJoinRequestBody(workspace(c.Genesis()), s, c.card, challenge, nil, maxFrame)
	if err != nil {
		return nil, err
	}
	sig, err := wire.SignStatement(wire.JoinStatement, body, c.card, c.keys.Signer, maxFrame)
	if err != nil {
		return nil, err
	}
	raw, _, err := wire.EncodeJoinRequestEnvelope(body, sig, maxFrame)
	return raw, err
}

func (c *Client) checkRequest(s Scope, raw []byte, expected DeviceID) (*wire.DeviceCard, error) {
	req, err := wire.DecodeJoinRequest(raw, maxFrame)
	if err != nil {
		return nil, ErrInvalid
	}
	body := &req.Request
	if req.Device != expected || body.Scope != s || body.Workspace != workspace(c.Genesis()) || body.Pause != nil ||
		wire.VerifyStatementSignature(wire.JoinStatement, req.Body, req.Signature, &body.Card, maxFrame) != nil {
		return nil, ErrDenied
	}
	value, err := envelope.Decrypt(body.Name, c.keys.Identity)
	digest := c.pinned.Admission
	if err != nil || !bytes.Equal(value, digest[:]) {
		return nil, ErrLate
	}
	return &body.Card, nil
}

func validRole(role Role) bool { return role == Reader || role == Writer }

type Admission struct {
	Request []byte
	Device  DeviceID
	Role    Role
	Label   string
}

func (c *Client) Admit(ctx context.Context, s Scope, raw []byte, expected DeviceID, role Role) error {
	return c.AdmitMany(ctx, s, []Admission{{Request: raw, Device: expected, Role: role}})
}

// AdmitMany checks every signed request and every independently approved
// device ID before a single publication. No partial enrollment.
func (c *Client) AdmitMany(ctx context.Context, s Scope, batch []Admission) error {
	if len(batch) == 0 || len(batch) > 4095 || s == (Scope{}) {
		return ErrInvalid
	}
	return c.update(ctx, s, func(v *view) error {
		if v.snap.Archived {
			return ErrDenied
		}
		for _, a := range batch {
			if !validRole(a.Role) || a.Label != "" && !validName(a.Label) {
				return ErrDenied
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			card, err := c.checkRequest(s, a.Request, a.Device)
			if err != nil {
				return err
			}
			if v.members[a.Device] != nil {
				return ErrConflict
			}
			v.members[a.Device] = &member{Card: card, Role: a.Role, Label: a.Label}
		}
		v.rotate(false)
		return nil
	})
}

// SetRole requires explicit previous rights. Removal and admission are
// separate transitions, so a removed writer cannot resume implicitly.
func (c *Client) SetRole(ctx context.Context, s Scope, id DeviceID, from, to Role) error {
	return c.setRole(ctx, s, nil, id, from, to)
}

// SetRoleAt applies a reviewed change only to that snapshot. Even if the
// device has since rejoined with the same rights, it needs a new review.
func (c *Client) SetRoleAt(ctx context.Context, s Scope, expected ID, id DeviceID, from, to Role) error {
	return c.setRole(ctx, s, &expected, id, from, to)
}

func (c *Client) setRole(ctx context.Context, s Scope, expected *ID, id DeviceID, from, to Role) error {
	if !validRole(from) || to != "" && !validRole(to) || from == to {
		return ErrDenied
	}
	if to == Reader {
		return c.downgrade(ctx, s, expected, id, ID{})
	}
	return c.update(ctx, s, func(v *view) error {
		if to == Writer && v.snap.Archived {
			return ErrDenied
		}
		if expected != nil {
			if err := v.confirmAnchor(*expected); err != nil {
				return err
			}
		}
		m := v.members[id]
		if m == nil || m.Role != from {
			return ErrConflict
		}
		if to == "" {
			if err := v.removalReview(id, from); err != nil {
				return err
			}
			delete(v.members, id)
			v.rotate(true)
		} else {
			// Read access is identical. Still publish a fresh roster and
			// anchor so no old writer can submit against the new rights.
			m.Role = to
			v.expire(true)
			v.rightsOnly = true
		}
		return nil
	})
}

// DesignateRecovery deliberately grants access to every scope, including
// future scopes. Withdrawing that permission rekeys every registered scope.
func (c *Client) DesignateRecovery(ctx context.Context, raw []byte, id DeviceID) error {
	if err := c.admin(ctx); err != nil {
		return err
	}
	card, err := c.checkRequest(Scope{}, raw, id)
	if err != nil {
		return err
	}
	if same(card, c.card) || c.pinned.recovery(card) || len(c.pinned.Guardians) >= 4 {
		return ErrDenied
	}
	h := c.nextHead()
	h.Guardians = append(slices.Clone(h.Guardians), card)
	return (&authorityChange{kind: addGuardian, target: id, head: h}).execute(ctx, c, ID{})
}

func (c *Client) DisableRecovery(ctx context.Context, id DeviceID) error {
	return c.DisableRecoveryReviewed(ctx, id, ID{})
}

func (c *Client) DisableRecoveryReviewed(ctx context.Context, id DeviceID, review ID) error {
	if err := c.admin(ctx); err != nil {
		return err
	}
	index := slices.Index(c.Info().Guardians, id)
	if index < 0 {
		return ErrDenied
	}
	h := c.nextHead()
	h.Guardians = slices.Delete(slices.Clone(h.Guardians), index, index+1)
	return (&authorityChange{kind: disableGuardian, target: id, head: h}).execute(ctx, c, review)
}

// TakeOver promotes only the current designated recovery device. It
// cannot preserve the former owner as an implicit member. The single
// signed transition covers every registered scope or none of them.
func (c *Client) TakeOver(ctx context.Context, expectedOwner DeviceID) error {
	return c.TakeOverReviewed(ctx, expectedOwner, ID{})
}

func (c *Client) TakeOverReviewed(ctx context.Context, expectedOwner DeviceID, review ID) error {
	if err := c.refresh(ctx); err != nil {
		return err
	}
	if !c.pinned.recovery(c.card) || c.Info().Owner != expectedOwner {
		return ErrDenied
	}
	h := c.nextHead()
	h.Owner, h.Guardians = c.card, nil
	return (&authorityChange{kind: promoteGuardian, target: expectedOwner, head: h}).execute(ctx, c, review)
}

// EmergencyRemove closes a broken inbox without certifying ANY unsealed
// changes. Only the last trusted snapshot is carried forward. The old
// inbox is not swept, and each sender keeps its unacknowledged drafts.
// This separate opt-in operation never runs as a fallback to SetRole.
func (c *Client) EmergencyRemove(ctx context.Context, s Scope, expected ID, id DeviceID, from Role) error {
	if !validRole(from) {
		return ErrDenied
	}
	if err := c.admin(ctx); err != nil {
		return err
	}
	if c.pinned.Scopes[s] != expected {
		return ErrConflict
	}
	v, err := c.readSnapshot(ctx, s)
	if err != nil {
		return err
	}
	defer v.close()
	if m := v.members[id]; m == nil || m.Role != from {
		return ErrConflict
	}
	delete(v.members, id)
	v.rotate(true)
	return c.publishEdit(ctx, v)
}
