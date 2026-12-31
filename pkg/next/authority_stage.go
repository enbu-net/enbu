package next

import (
	"context"
	"crypto/rand"
	"errors"
	"strings"
	"time"

	"github.com/enbu-net/enbu/pkg/clock"
)

// Only freshly encrypted metadata and unique cleanup pages are tracked.
// File bodies, incoming changes and signed controls are never eligible.
const (
	preparedName   = "unpublished-membership"
	preparedDomain = "enbu.next.unpublished.membership"
)

type unpublished struct {
	_       struct{} `cbor:",toarray"`
	Genesis ID
	Names   []string
	Batch   ID
	Page    int
}

type authorityStage struct {
	Remote
	pending    unpublished
	client     *Client
	publishing bool
}

func metadataName(k string) bool {
	if len(k) != 66 {
		return false
	}
	switch k[:2] {
	case accessPrefix, snapshotPrefix, leafPrefix, receiptPrefix, planPrefix:
		return true
	}
	return false
}

func (st *authorityStage) Create(ctx context.Context, key string, b []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if strings.HasPrefix(key, "r-") {
		// Disarm deletion durably before any possibly accepted control PUT.
		if err := st.client.releaseStage(st.pending.Page); err != nil {
			return err
		}
		st.publishing = true
	} else {
		if !metadataName(key) || key[2:] != hexID(hash(b)) {
			return ErrInvalid
		}
		if err := st.prepare(key); err != nil {
			return err
		}
	}
	return st.Remote.Create(ctx, key, b)
}

func (c *Client) cleanupPrepared(ctx context.Context) error {
	var pending unpublished
	err := c.readLocal(preparedName, preparedDomain, &pending)
	if errors.Is(err, ErrAbsent) {
		return nil
	}
	if err != nil {
		return err
	}
	if pending.Genesis != c.Genesis() {
		return ErrConflict
	}
	return c.discardPrepared(ctx, &pending)
}

func (c *Client) deleteStaged(ctx context.Context, p *unpublished) error {
	for _, k := range p.Names {
		if !metadataName(k) {
			return ErrInvalid
		}
		if err := c.remote.Delete(ctx, k); err != nil && !errors.Is(err, ErrAbsent) {
			return err
		}
	}
	return nil
}

func (c *Client) endStage(ctx context.Context, st *authorityStage) error {
	c.remote = st.Remote
	// An ambiguous publication is never grounds to delete metadata.
	if st.publishing || len(st.pending.Names) == 0 {
		return nil
	}

	cleanup, cancel := clock.WithTimeout(context.WithoutCancel(ctx), c.clock, 5*time.Second)
	defer cancel()
	return c.cleanupPrepared(cleanup)
}

func (c *Client) beginStage(ctx context.Context) (*authorityStage, error) {
	if err := c.cleanupPrepared(ctx); err != nil {
		return nil, err
	}
	st := &authorityStage{Remote: c.remote, client: c, pending: unpublished{Genesis: c.Genesis()}}
	rand.Read(st.pending.Batch[:])
	c.remote = st
	return st, nil
}

func (ch *authorityChange) publish(ctx context.Context, c *Client, hold bool) (err error) {
	st, err := c.beginStage(ctx)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, c.endStage(ctx, st)) }()
	var protect []Scope
	for i := range ch.entries {
		e := &ch.entries[i]
		active, stageErr := ch.stage(ctx, c, e, hold)
		if stageErr != nil {
			return stageErr
		}
		if active {
			protect = append(protect, e.scope)
		}
	}
	// Persist conservative hints before publication. Even when a reply is
	// lost, the next open can warn without reloading every environment.
	if err = c.rememberProtection(protect); err != nil {
		return err
	}
	return c.publish(ctx, ch.head)
}

func (ch *authorityChange) stage(ctx context.Context, c *Client, e *inboxSelection, hold bool) (bool, error) {
	v, err := c.readSnapshot(ctx, e.scope)
	if err != nil {
		return false, err
	}
	defer v.close()
	// Each accepted statement ID authenticates its exact original payload.
	// A later submission to the old inbox remains unacknowledged.
	if !hold && len(e.names) > 0 {
		if err = e.replay(ctx, c, v); err != nil {
			return false, err
		}
	}
	// An accepted replacement can make a partially rewritten stream
	// obsolete even when rotation ends with this very checkpoint.
	if err = c.trimWork(v); err != nil {
		return false, err
	}
	switch ch.kind {
	case reduceRights:
		v.members[ch.target].Role = Reader
		v.expire(true)
		v.rightsOnly = true
	case revokeEverywhere:
		delete(v.members, ch.target)
		v.rotate(true)
	case disableGuardian, promoteGuardian, addGuardian:
		for id, m := range v.members {
			if m.Role == Owner || m.Role == Recovery {
				delete(v.members, id)
			}
		}
		v.closeAdmissions = true
		v.rotate(ch.kind != addGuardian)
	}
	if err = c.checkpointVerified(ctx, ch.head, v); err != nil {
		return false, err
	}
	return v.snap.Rotation.Active, nil
}

func (c *Client) rememberProtection(scopes []Scope) error {
	for _, s := range scopes {
		if c.protecting == nil {
			c.protecting = map[Scope]bool{}
		}
		c.protecting[s] = true
		c.planDirty = true
	}
	return c.savePlan()
}
