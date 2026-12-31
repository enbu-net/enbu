package next

import (
	"context"
	"encoding/hex"
	"errors"
	"strconv"
	"time"

	"github.com/enbu-net/enbu/pkg/clock"
)

// Record the exact unique keys before staging a remote object. Keep
// replacement writes bounded as the number of affected pages grows.
const (
	stagePageSize = 64
	stageBacklog  = 64
	backlogName   = "unpublished-backlog"
	backlogDomain = "enbu.next.unpublished.backlog"
)

// Pages carry their batch in the name, so a later change never replaces a
// page that an older, postponed cleanup still needs.
func stagePage(batch ID, n int) string {
	return preparedName + "-" + hex.EncodeToString(batch[:16]) + "-" + strconv.Itoa(n)
}

func (st *authorityStage) prepare(name string) error {
	p := &st.pending
	if len(p.Names) == stagePageSize {
		if err := st.client.writeLocal(stagePage(p.Batch, p.Page), preparedDomain, p); err != nil {
			return err
		}
		p.Page++
		p.Names = nil
	}
	p.Names = append(p.Names, name)
	return st.client.writeLocal(preparedName, preparedDomain, p)
}

// Only the main marker or a backlog entry authorizes a cleanup. Indexed
// pages alone are inert, even if the process dies while releasing them.
func (c *Client) releaseStage(p *unpublished) error {
	// An atomic replacement also protects against recovery of a directory
	// entry after an interrupted unlink. The empty record authorizes nothing.
	if err := c.writeLocal(preparedName, preparedDomain, &unpublished{Genesis: c.Genesis()}); err != nil {
		return err
	}
	if err := c.local.Remove(preparedName); err != nil && !errors.Is(err, ErrAbsent) {
		return err
	}
	c.dropPages(p)
	return nil
}

func (c *Client) dropPages(p *unpublished) {
	for i := range p.Page {
		_ = c.local.Remove(stagePage(p.Batch, i))
	}
}

func (c *Client) stagedRecord() (*unpublished, error) {
	var p unpublished
	if err := c.readLocal(preparedName, preparedDomain, &p); err != nil {
		return nil, err
	}
	if p.Genesis != c.Genesis() {
		return nil, ErrConflict
	}
	return &p, nil
}

func (c *Client) cleanupStage(ctx context.Context) error {
	p, err := c.stagedRecord()
	if errors.Is(err, ErrAbsent) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := c.discardPrepared(ctx, p); err != nil {
		return err
	}
	return c.releaseStage(p)
}

// cleanupPrepared also retries the changes that beginStage set aside.
func (c *Client) cleanupPrepared(ctx context.Context) error {
	if err := c.cleanupStage(ctx); err != nil {
		return err
	}
	list, err := c.backlog()
	if err != nil {
		return err
	}
	for len(list) > 0 {
		p := list[0]
		if err := c.discardPrepared(ctx, p); err != nil {
			return err
		}
		list = list[1:]
		if err := c.writeLocal(backlogName, backlogDomain, list); err != nil {
			return err
		}
		c.dropPages(p)
	}
	return nil
}

// A failed cleanup, such as one without delete rights, must never block a
// revocation. The records name only objects whose control was never sent,
// so they stay valid grounds for deletion however late the retry runs.
func (c *Client) clearStage(ctx context.Context) error {
	cleanup, cancel := clock.WithTimeout(ctx, c.clock, 5*time.Second)
	defer cancel()
	cleanupErr := c.cleanupStage(cleanup)
	if cleanupErr == nil {
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(cleanupErr, ErrFork) {
		return cleanupErr
	}
	p, err := c.stagedRecord()
	if errors.Is(err, ErrInvalid) || errors.Is(err, ErrAbsent) {
		// An unreadable marker authorizes nothing and can be replaced.
		return nil
	}
	if err != nil {
		return err
	}
	return c.postpone(p)
}

// Save the backlog before the main marker is reused. A crash in between
// leaves the same batch in both places, and repeating a delete is harmless.
func (c *Client) postpone(p *unpublished) error {
	list, err := c.backlog()
	if errors.Is(err, ErrInvalid) {
		list, err = nil, nil
	}
	if err != nil {
		return err
	}
	for _, old := range list {
		if old.Batch == p.Batch {
			return nil
		}
	}
	list = append(list, p)
	var forgotten []*unpublished
	if len(list) > stageBacklog {
		// Past the limit only orphaned ciphertext is forgotten.
		forgotten, list = list[:1], list[1:]
	}
	if err := c.writeLocal(backlogName, backlogDomain, list); err != nil {
		return err
	}
	for _, old := range forgotten {
		c.dropPages(old)
	}
	return nil
}

func (c *Client) backlog() ([]*unpublished, error) {
	var list []*unpublished
	err := c.readLocal(backlogName, backlogDomain, &list)
	if errors.Is(err, ErrAbsent) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	for _, p := range list {
		if p == nil || p.Genesis != c.Genesis() {
			return nil, ErrInvalid
		}
	}
	return list, nil
}

func (c *Client) discardPrepared(ctx context.Context, p *unpublished) error {
	if err := c.deleteStaged(ctx, p); err != nil {
		return err
	}
	for i := range p.Page {
		var part unpublished
		if err := c.readLocal(stagePage(p.Batch, i), preparedDomain, &part); errors.Is(err, ErrAbsent) {
			// Already cleaned through the other copy of this record.
			continue
		} else if err != nil {
			return err
		}
		if part.Batch != p.Batch || part.Page != i || part.Genesis != p.Genesis {
			return ErrInvalid
		}
		if err := c.deleteStaged(ctx, &part); err != nil {
			return err
		}
	}
	return nil
}
