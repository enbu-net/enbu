package app

import (
	"slices"

	"github.com/enbu-net/enbu/pkg/policy"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

// takeoverHeads are the revisions of resource this device trusts whose author
// next no longer lets write it: on each path down from a trusted head, the
// first revision whose author loses the right. A head stands for its history
// only while it is trusted itself; when a concurrent Control change takes the
// right from the head's author too, readers set the head aside and its
// parents stand in for it, so the revision beneath it whose author this
// change takes the right from must be vouched for as well, or what it wrote
// would be lost although every device had read it. The walk stops at each
// revision it lists, so the listing stays about as wide as the heads, however
// long the history and however many writers lose the right.
func (s *session) takeoverHeads(sv *wsp.StateView, next *wsp.Control, resource string) ([]digest.Digest, error) {
	trusted, err := s.trustedHeads(sv)
	if err != nil {
		return nil, err
	}
	losing := losingWriters(next, resource)
	seen := map[digest.Digest]bool{}
	stack := make([]digest.Digest, 0, len(trusted))
	for _, h := range trusted {
		stack = append(stack, h.Digest)
	}
	var heads []digest.Digest
	for len(stack) > 0 {
		rev := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		h := viewState(sv, rev)
		if seen[rev] || h == nil || !sv.Compacted.Mergeable(rev) {
			continue
		}
		seen[rev] = true
		listed, err := s.takenOver(h, losing)
		if err != nil {
			return nil, err
		}
		if listed {
			heads = append(heads, rev)
			continue
		}
		stack = append(stack, h.Parents...)
	}
	slices.Sort(heads)
	return heads, nil
}

// takenOver reports whether h is a revision its author wrote with the right
// to, which losing says the new Control takes away.
func (s *session) takenOver(h *wsp.VerifiedState, losing func(signing.DeviceID) (bool, error)) (bool, error) {
	lost, err := losing(h.Author)
	if err != nil {
		return false, err
	}
	if !lost {
		return false, nil
	}
	return s.headCurrent(h)
}

// losingWriters reports, per author, whether next leaves them unable to
// write resource.
func losingWriters(next *wsp.Control, resource string) func(signing.DeviceID) (bool, error) {
	var d *policy.Decision
	memo := map[signing.DeviceID]bool{}
	return func(author signing.DeviceID) (bool, error) {
		if lost, ok := memo[author]; ok {
			return lost, nil
		}
		if d == nil {
			var err error
			if d, err = next.Decision(); err != nil {
				return false, wspError(err)
			}
		}
		_, member := next.Principal(author)
		lost := !member || !d.Allowed(string(author), policy.EnvWrite, policy.Target{Env: resource})
		memo[author] = lost
		return lost, nil
	}
}

// viewState is the verified revision rev of sv, or nil when sv does not hold it.
func viewState(sv *wsp.StateView, rev digest.Digest) *wsp.VerifiedState {
	if st, ok := sv.States[rev]; ok {
		return st
	}
	if i := slices.IndexFunc(sv.Heads, func(h *wsp.VerifiedState) bool { return h.Digest == rev }); i >= 0 {
		return sv.Heads[i]
	}
	return nil
}
