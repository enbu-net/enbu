package next

import "context"

// ConfigureEnvironment keeps the existing readers and data. A suspended
// environment still permits protection work, recovery and revocations.
func (c *Client) ConfigureEnvironment(ctx context.Context, s Scope, expected ID, label string, archived bool) error {
	if !validName(label) {
		return ErrInvalid
	}
	return c.update(ctx, s, func(v *view) error {
		if err := v.confirmAnchor(expected); err != nil {
			return err
		}
		if v.snap.Archived != archived || v.snap.Label != label {
			v.closeAdmissions = true
		}
		v.snap.Label, v.snap.Archived = label, archived
		return nil
	})
}

// CheckpointBatch lets the owner bound an ongoing folder import. Only
// this exact checkpoint may advance the approved anchor between files.
func (c *Client) CheckpointBatch(ctx context.Context, s Scope, expected ID) (ID, error) {
	err := c.update(ctx, s, func(v *view) error {
		if err := v.confirmAnchor(expected); err != nil {
			return err
		}
		if v.snap.Archived {
			return ErrDenied
		}
		return nil
	})
	if err != nil {
		return ID{}, err
	}
	return c.pinned.Scopes[s], nil
}
