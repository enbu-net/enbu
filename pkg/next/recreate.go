package next

import (
	"context"

	wire "github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// A name whose every current version is a deletion holds no shared content.
// It can be shared again without replacing anyone's edit.
func (v *view) deletedOnly(heads []wire.VersionID) bool {
	for _, k := range heads {
		if v.live[k].Value != nil {
			return false
		}
	}
	return len(heads) > 0
}

// Vacant returns the observation token for sharing a file under an unused or
// deleted name. A deleted name needs a reviewed anchor. Publication checks
// the anchor and token again, so a version that arrives later is kept.
func (c *Client) Vacant(ctx context.Context, s Scope, a ID, name string) (string, error) {
	if err := CheckFileName(name); err != nil {
		return "", err
	}
	if err := c.refresh(ctx); err != nil {
		return "", err
	}
	v, err := c.fileView(ctx, s, name)
	if err != nil {
		return "", err
	}
	defer v.close()
	if a != (ID{}) && a != v.anchor {
		return "", ErrLate
	}
	if v.pending+v.invalid != 0 {
		return "", ErrIncomplete
	}
	heads := v.heads(name)
	if len(heads) == 0 {
		return "", nil
	}
	if a == (ID{}) || !v.deletedOnly(heads) {
		return "", ErrConflict
	}
	return token(heads), nil
}

// vacantEdit addresses a new file at an unused or deleted name.
func (c *Client) vacantEdit(ctx context.Context, s Scope, a ID, name string) (Edit, error) {
	expected, err := c.Vacant(ctx, s, a, name)
	return Edit{Anchor: a, Name: name, Expected: expected, Resolve: expected != ""}, err
}

// Re-creating a deleted name needs an explicit decision for the reviewed
// audience, and the exact deletions the person saw or their exact absence.
func (c *Client) recreating(ctx context.Context, s Scope, e Edit) error {
	if !e.Resolve || e.Anchor == (ID{}) {
		return ErrConflict
	}
	if e.Expected == "" {
		return nil // Upload checks the absence of every version.
	}
	current, err := c.Vacant(ctx, s, e.Anchor, e.Name)
	if err == nil && current != e.Expected {
		return ErrConflict
	}
	return err
}
