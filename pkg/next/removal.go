package next

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"slices"

	wire "github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// ErrReviewRequired leaves permissions unchanged. The owner must choose
// whether to finish verifying the inbox or keep all its edits as drafts.
var ErrReviewRequired = errors.New("pending changes require review before changing permissions")

// AffectedScope describes a reviewed rights change, including any unsealed edits.
type AffectedScope struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Role    Role   `json:"role"`
	Changes int    `json:"changes"`
}

type ReviewRequiredError struct {
	Affected []AffectedScope
	Review   ID
	Changes  int
}

func (r *ReviewRequiredError) Error() string { return ErrReviewRequired.Error() }
func (r *ReviewRequiredError) Unwrap() error { return ErrReviewRequired }

// Bound interactive verification independently by bytes and requests. An
// already checkpointed file does not count, regardless of its size.
func (v *view) removalReview(id DeviceID, from Role) error {
	err := newVerificationBudget().consume(v)
	if errors.Is(err, ErrReviewRequired) {
		return &ReviewRequiredError{Review: v.removalToken(id, from), Changes: len(v.applied) + v.pending}
	}
	return err
}

type verificationBudget struct{ left, reads uint64 }

func newVerificationBudget() *verificationBudget {
	return &verificationBudget{left: 4 * ChunkSize, reads: 64}
}

func (b *verificationBudget) consume(v *view) error {
	if len(v.applied) == 0 {
		return nil
	}
	applied := make(map[wire.StatementID]bool, len(v.applied))
	for _, entry := range v.applied {
		applied[entry] = true
	}

	for k, row := range v.live {
		if !applied[k.Commit] || row.Value == nil {
			continue
		}
		d, err := descriptor(row.Value)
		if errors.Is(err, errInline) {
			continue
		}
		if err != nil {
			return err
		}
		clear(d.Key)
		parts := partCount(d.Size)
		if d.Size > b.left || parts > b.reads {
			return ErrReviewRequired
		}
		b.left -= d.Size
		b.reads -= parts
	}
	return nil
}

// A snapshot alone cannot detect new arrivals in its still-open inbox.
func (v *view) removalToken(id DeviceID, from Role) ID {
	h := sha256.New()
	h.Write(associated(v.scope, "review-removal"))
	h.Write(v.anchor[:])
	h.Write(id[:])
	h.Write([]byte(from))
	slices.SortFunc(v.applied, func(a, b wire.StatementID) int { return bytes.Compare(a[:], b[:]) })
	for _, entry := range v.applied {
		h.Write(entry[:])
	}
	h.Write([]byte("withheld"))
	slices.SortFunc(v.withheld, func(a, b Withheld) int { return bytes.Compare(a.ID[:], b.ID[:]) })
	for i := range v.withheld {
		h.Write(v.withheld[i].ID[:])
	}
	return ID(h.Sum(nil))
}

// StopReviewed closes the exact inbox the owner chose to hold. A later
// submission racing publication still has no receipt and remains a draft.
func (c *Client) StopReviewed(ctx context.Context, s Scope, expected ID, id DeviceID, from Role, review ID) error {
	if err := c.admin(ctx); err != nil {
		return err
	}
	if c.pinned.Scopes[s] != expected || review == (ID{}) {
		return ErrConflict
	}
	v, err := c.readView(ctx, s)
	if err != nil {
		return err
	}
	err = v.confirmAnchor(expected)
	if err == nil {
		err = v.removalReview(id, from)
	}
	v.close()
	var current *ReviewRequiredError
	if !errors.As(err, &current) || current.Review != review {
		return ErrConflict
	}
	return c.EmergencyRemove(ctx, s, expected, id, from)
}
