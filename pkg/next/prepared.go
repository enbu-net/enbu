package next

import (
	"context"
	"errors"
	"strconv"
)

// Record the exact unique keys before staging a remote object. Keep
// replacement writes bounded as the number of affected pages grows.
const stagePageSize = 64

func stagePage(n int) string { return preparedName + "-" + strconv.Itoa(n) }

func (st *authorityStage) prepare(name string) error {
	p := &st.pending
	if len(p.Names) == stagePageSize {
		if err := st.client.writeLocal(stagePage(p.Page), preparedDomain, p); err != nil {
			return err
		}
		p.Page++
		p.Names = nil
	}
	p.Names = append(p.Names, name)
	return st.client.writeLocal(preparedName, preparedDomain, p)
}

// Only the main marker authorizes a cleanup. Indexed pages alone are
// inert, even if the process dies while releasing them.
func (c *Client) releaseStage(pages int) error {
	// An atomic replacement also protects against recovery of a directory
	// entry after an interrupted unlink. The empty record authorizes nothing.
	if err := c.writeLocal(preparedName, preparedDomain, &unpublished{Genesis: c.Genesis()}); err != nil {
		return err
	}
	if err := c.local.Remove(preparedName); err != nil && !errors.Is(err, ErrAbsent) {
		return err
	}
	for i := range pages {
		_ = c.local.Remove(stagePage(i))
	}
	return nil
}
func (c *Client) discardPrepared(ctx context.Context, p *unpublished) error {
	if err := c.deleteStaged(ctx, p); err != nil {
		return err
	}
	for i := range p.Page {
		var part unpublished
		if err := c.readLocal(stagePage(i), preparedDomain, &part); err != nil {
			return err
		}
		if part.Batch != p.Batch || part.Page != i || part.Genesis != p.Genesis {
			return ErrInvalid
		}
		if err := c.deleteStaged(ctx, &part); err != nil {
			return err
		}
	}
	return c.releaseStage(p.Page)
}
