package app

import (
	"slices"

	"github.com/enbu-net/enbu/pkg/protocol"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

// trustedHeads picks the heads this device may read as current. A head must be
// written by a current member, or be one this device accepted while its author
// was a member (so an admin can take over what a since-removed member last
// wrote). A head failing both is not an error, because anyone able to write to
// storage can publish one; it is set aside and its parents stand in for it
// (protocol.TrustedHeads), so it neither injects content nor blocks reading.
func (s *session) trustedHeads(sv *wsp.StateView) ([]*wsp.VerifiedState, error) {
	return s.trustedHeadsExcept(sv, nil)
}

// trustedHeadsExcept is trustedHeads that also sets aside the revisions in
// stranded: a write published them below a compaction floor and writes their
// change again above it.
func (s *session) trustedHeadsExcept(sv *wsp.StateView, stranded map[digest.Digest]bool) ([]*wsp.VerifiedState, error) {
	state := func(rev string) *wsp.VerifiedState { return stateByRevision(sv, rev) }
	// The pick is pure, so the first evaluation that failed is kept here and
	// returned once it is done.
	var failed error
	trusted := func(rev string) bool {
		if failed != nil {
			return false
		}
		h := state(rev)
		// An administrator removing a member may quarantine only that
		// member's revisions after their resource exceeds a merge bound.
		// Treat them like any other set-aside head and walk to their parents.
		if s.quarantined[h.Resource][h.Digest] {
			return false
		}
		// A stranded revision whose history is still there is merged as
		// an ordinary head: every reader may already have seen it, so the
		// write again must merge it too instead of overwriting what it
		// conflicts with.
		if stranded[h.Digest] && !parentsPresent(sv, h) {
			return false
		}
		// A revision a compaction record removes is history, even while
		// storage still shows it. A head below a floor that no record lists
		// was published while a compaction ran, and is merged.
		if !sv.Compacted.Mergeable(h.Digest) {
			return false
		}
		// A revision counts only from someone the policy let write it, when
		// they wrote it and ever since: a viewer's signature adds nothing.
		// One whose author lost that right counts only when the Control
		// that took it away vouched for it, so what a device had seen or
		// accepted changes nothing. A compaction's floor stands for the
		// history it removed.
		for _, check := range []func() (bool, error){
			func() (bool, error) { return s.headCurrent(h) },
			func() (bool, error) { return s.vouched(sv, h) },
			func() (bool, error) { return s.keptByCompaction(sv, h) },
		} {
			ok, err := check()
			if err != nil {
				failed = err
				return false
			}
			if ok {
				return true
			}
		}
		return false
	}
	picked := protocol.TrustedHeads(protocol.Revisions{
		Heads: stateNames(sv.Heads),
		Parents: func(rev string) []string {
			var present []string
			for _, p := range state(rev).Parents {
				if _, ok := sv.States[p]; ok {
					present = append(present, string(p))
				}
			}
			return present
		},
		Covers: func(rev, ancestor string) bool {
			return sv.Graph.Ancestors(digest.Digest(rev))[digest.Digest(ancestor)]
		},
	}, trusted)
	if failed != nil {
		return nil, failed
	}
	out := make([]*wsp.VerifiedState, len(picked))
	for i, rev := range picked {
		out[i] = state(rev)
	}
	return out, nil
}

func stateNames(states []*wsp.VerifiedState) []string {
	out := make([]string, len(states))
	for i, st := range states {
		out[i] = string(st.Digest)
	}
	return out
}

func stateByRevision(sv *wsp.StateView, rev string) *wsp.VerifiedState {
	if st, ok := sv.States[digest.Digest(rev)]; ok {
		return st
	}
	i := slices.IndexFunc(sv.Heads, func(h *wsp.VerifiedState) bool { return string(h.Digest) == rev })
	return sv.Heads[i]
}
