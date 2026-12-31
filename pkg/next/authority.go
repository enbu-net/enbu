package next

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/enbu-net/enbu/pkg/clock"
)

type authorityAction byte

const (
	revokeEverywhere authorityAction = iota + 1
	reduceRights
	disableGuardian
	promoteGuardian
	addGuardian
)

type authorityChange struct {
	kind    authorityAction
	target  DeviceID
	only    Scope
	head    *control
	entries []inboxSelection
	token   ID
	review  ReviewRequiredError
}

type inboxSelection struct {
	scope Scope
	names []string
}

// RemovalPreview always names the exact authorized device, never a label
// which could refer to several different computers.
type RemovalPreview struct {
	Review   ID
	Affected []AffectedScope
}

func (c *Client) PreviewDeviceRemoval(ctx context.Context, id DeviceID) (*RemovalPreview, error) {
	if err := c.admin(ctx); err != nil {
		return nil, err
	}
	ch := authorityChange{kind: revokeEverywhere, target: id, head: c.nextHead()}
	if err := ch.scan(ctx, c); err != nil {
		return nil, err
	}
	return &RemovalPreview{Review: ch.token, Affected: ch.review.Affected}, nil
}

// RemoveDevice changes every membership for this device or none of them.
// Owner and recovery roles can never be removed through this path.
func (c *Client) RemoveDevice(ctx context.Context, id DeviceID, review ID) error {
	if err := c.admin(ctx); err != nil {
		return err
	}
	if review == (ID{}) {
		return ErrConflict
	}
	ch := authorityChange{kind: revokeEverywhere, target: id, head: c.nextHead()}
	return ch.execute(ctx, c, review)
}

func (c *Client) downgrade(ctx context.Context, s Scope, expected *ID, id DeviceID, review ID) error {
	if err := c.admin(ctx); err != nil {
		return err
	}
	a, ok := c.pinned.Scopes[s]
	if !ok || expected != nil && *expected != a {
		return ErrConflict
	}
	ch := authorityChange{kind: reduceRights, target: id, only: s, head: c.nextHead()}
	return ch.execute(ctx, c, review)
}

// DowngradeReviewed holds exactly the unsealed edits identified to the
// administrator before reducing an editor's rights to read-only.
func (c *Client) DowngradeReviewed(ctx context.Context, s Scope, expected ID, id DeviceID, review ID) error {
	if review == (ID{}) {
		return ErrConflict
	}
	return c.downgrade(ctx, s, &expected, id, review)
}

func (ch *authorityChange) match(v *view) (bool, error) {
	m := v.members[ch.target]
	switch ch.kind {
	case revokeEverywhere:
		if m == nil {
			return false, nil
		}
		if !validRole(m.Role) {
			return false, ErrDenied
		}
	case reduceRights:
		if m == nil || m.Role != Writer {
			return false, ErrConflict
		}
	case addGuardian:
		if m != nil {
			return false, ErrConflict
		}
	case disableGuardian:
		if m == nil || m.Role != Recovery {
			return false, ErrDenied
		}
	case promoteGuardian:
		if m == nil || m.Role != Owner {
			return false, ErrDenied
		}
	}
	return true, nil
}

func (ch *authorityChange) selectScope(ctx context.Context, c *Client, s Scope) error {
	v, err := c.readRoot(ctx, s)
	if err != nil {
		return err
	}
	defer v.close()
	if include, e := ch.match(v); e != nil || !include {
		return e
	}
	names, err := c.inboxNames(ctx, v.anchor)
	if err != nil {
		return err
	}
	a := AffectedScope{ID: scopeName(s), Label: v.snap.Label, Changes: len(names)}
	if m := v.members[ch.target]; m != nil {
		a.Role = m.Role
	}
	ch.entries = append(ch.entries, inboxSelection{scope: s, names: names})
	ch.review.Changes += len(names)
	ch.review.Affected = append(ch.review.Affected, a)
	return nil
}

// Compute the review from verified membership plus the complete list of
// pending names. A missing body cannot prevent reviewing a hold. A change
// to the head, target, operation or pending set invalidates approval.
func (ch *authorityChange) scan(ctx context.Context, c *Client) error {
	for _, s := range ordered(c.pinned.Scopes) {
		if ch.kind == reduceRights && s != ch.only {
			continue
		}
		if err := ch.selectScope(ctx, c, s); err != nil {
			return err
		}
	}
	if len(ch.entries) == 0 {
		return ErrMissing
	}
	h := sha256.New()
	h.Write([]byte("enbu.next.membership.review"))
	h.Write([]byte{byte(ch.kind)})
	h.Write(ch.target[:])
	// A takeover also depends on which guardian becomes the new owner.
	h.Write(c.id[:])
	h.Write(ch.head.Previous[:])
	for _, entry := range ch.entries {
		h.Write(entry.scope[:])
		h.Write(binary.BigEndian.AppendUint64(nil, uint64(len(entry.names))))
		for _, k := range entry.names {
			digest := hash([]byte(k))
			h.Write(digest[:])
		}
	}
	ch.token = ID(h.Sum(nil))
	h.Write([]byte("hold"))
	ch.review.Review = ID(h.Sum(nil))
	return nil
}

func (c *Client) inboxNames(ctx context.Context, a ID) ([]string, error) {
	p := inbox(a)
	names, err := c.remote.List(ctx, p)
	if errors.Is(err, ErrLimit) {
		names = nil
		prefixes := append(strings.Split("0123456789abcdef", ""), batchRoute+"-")
		for _, prefix := range prefixes {
			keys, e := c.collect(ctx, p+prefix)
			if e != nil {
				return nil, e
			}
			names = append(names, keys...)
		}
		if len(names) == 0 {
			return nil, ErrIncomplete
		}
	} else if err != nil {
		return nil, err
	}
	for _, name := range names {
		if !strings.HasPrefix(name, p) {
			return nil, ErrInvalid
		}
	}
	slices.Sort(names)
	return slices.Compact(names), nil
}

func (e *inboxSelection) replay(ctx context.Context, c *Client, v *view) error {
	if err := c.replayGroup(ctx, v, e.names); err != nil {
		return err
	}
	// Quarantined objects are not edits. A withheld edit needs a review.
	if v.pending != 0 || len(v.applied)+v.invalid != len(e.names) {
		return ErrIncomplete
	}
	return nil
}

// No workspace object is written before all affected environments pass.
// Keep at most one expanded inventory in memory. One interactive budget
// covers all selected environments, not one allowance per environment.
func (ch *authorityChange) verify(ctx context.Context, c *Client) error {
	verification := ctx
	var budget *verificationBudget
	if ch.kind != addGuardian && ch.review.Changes > 0 {
		if ch.review.Changes > 4096 {
			return &ch.review
		}
		budget = newVerificationBudget()
		var cancel context.CancelFunc
		verification, cancel = clock.WithTimeout(ctx, c.clock, 10*time.Second)
		defer cancel()
	}
	for i := range ch.entries {
		e := &ch.entries[i]
		v, err := c.readSnapshot(ctx, e.scope)
		if err != nil {
			return err
		}
		err = e.verify(verification, c, v, budget)
		v.close()
		if err == nil {
			continue
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, ErrFork) || ch.kind == addGuardian {
			return err
		}
		return &ch.review
	}
	return nil
}

func (e *inboxSelection) verify(ctx context.Context, c *Client, v *view, budget *verificationBudget) error {
	if len(e.names) == 0 {
		return nil
	}
	if err := e.replay(ctx, c, v); err != nil {
		return err
	}
	if budget != nil {
		if err := budget.consume(v); err != nil {
			return err
		}
	}
	return c.verifyNew(ctx, v)
}

func (ch *authorityChange) execute(ctx context.Context, c *Client, review ID) error {
	if err := ch.scan(ctx, c); err != nil {
		return err
	}
	hold := review != (ID{}) && ch.review.Changes > 0 && review == ch.review.Review
	if !hold {
		if review != (ID{}) && (ch.kind != revokeEverywhere || review != ch.token) {
			return ErrConflict
		}
		if err := ch.verify(ctx, c); err != nil {
			return err
		}
	}
	if ch.kind == addGuardian {
		if err := c.prepareForwarding(ctx, ch.head); err != nil {
			return err
		}
	}
	if err := ch.publish(ctx, c, hold); err != nil {
		return err
	}
	if ch.kind == addGuardian {
		// A failed follow-up sweep must not report the published change as
		// rejected. Any remaining cleanup continues on ordinary ticks.
		_, _, _ = c.sweepDelegated(ctx, AutoDeletes)
	}
	return nil
}
