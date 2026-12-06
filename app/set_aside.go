package app

import (
	"slices"
	"time"

	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

// SetAsideRevision is a revision its author wrote while allowed to that
// every device now sets aside: a Control change took the author's right to
// write away without vouching for it (Control.Takeovers). The official
// client vouches for every head it sees, so this is a write that raced the
// change, or an admin whose client left the list out; signatures cannot
// tell which, so enbu shows it rather than refusing anything. An admin can
// review it (ReviewRemovedRevision) until a compaction removes it.
type SetAsideRevision struct {
	Revision  string    `json:"revision"` // the full digest, for review
	Timestamp time.Time `json:"timestamp"`
	// Author is the device that wrote it, By the one whose Control change
	// took the author's right away: names as the Controls give them, or
	// fingerprints.
	Author string `json:"author"`
	By     string `json:"by"`
}

// setAside lists the heads of sv outside the history of trusted, the heads
// this device reads as current, that their authors wrote with the right to
// and lost since (SetAsideRevision), oldest first.
func (s *session) setAside(sv *wsp.StateView, trusted []*wsp.VerifiedState) ([]SetAsideRevision, error) {
	history := historyStates(sv, trusted)
	var out []SetAsideRevision
	for _, h := range sv.Heads {
		if history[h.Digest] != nil || !sv.Compacted.AboveFloors(sv.Graph, h.Digest) {
			continue
		}
		by, took, err := s.tookWriteFrom(h)
		if err != nil {
			return nil, err
		}
		if !took {
			continue
		}
		out = append(out, SetAsideRevision{
			Revision:  h.Digest.String(),
			Timestamp: time.Unix(h.CreatedAt, 0).UTC(),
			Author:    s.deviceName(h.Control, h.Author),
			By:        s.deviceName(by.Digest, by.Author),
		})
	}
	slices.SortFunc(out, func(a, b SetAsideRevision) int {
		return a.Timestamp.Compare(b.Timestamp)
	})
	return out, nil
}

// tookWriteFrom returns the first Control since the one h names that took
// h's author's right to write h's resource away (lostWrite), when the
// author had that right under the Control h names, and whether there is one.
func (s *session) tookWriteFrom(h *wsp.VerifiedState) (*wsp.Verified, bool, error) {
	under, ok := s.view.Get(h.Control)
	if !ok {
		return nil, false, nil
	}
	if _, member := under.Principal(h.Author); !member {
		return nil, false, nil
	}
	may, err := s.mayWriteAt(under, h.Author, h.Resource)
	if err != nil || !may {
		return nil, false, err
	}
	controls := s.view.Since(h.Control, s.head.Digest)
	for i, c := range controls {
		lost, err := s.lostWrite(c, i == 0 || c.Digest == s.head.Digest, h.Control, h.Author, h.Resource)
		if err != nil {
			return nil, false, err
		}
		if lost {
			return c, true, nil
		}
	}
	return nil, false, nil
}

// deviceName names id: as the current Control does, else as the Control
// control did, else by its fingerprint.
func (s *session) deviceName(control digest.Digest, id signing.DeviceID) string {
	if p, ok := s.head.Principal(id); ok && p.Name != "" {
		return p.Name
	}
	if c, ok := s.view.Get(control); ok {
		if p, ok := c.Principal(id); ok && p.Name != "" {
			return p.Name
		}
	}
	return id.Fingerprint()
}
