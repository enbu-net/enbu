package app

import (
	"slices"

	"github.com/enbu-net/enbu/pkg/policy"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

// takeoverHeads are the revisions of resource this device trusts whose author
// next no longer lets write it: for each such author, its newest revisions in
// the history of the trusted heads. A head stands for its history only while
// it is trusted itself; when a concurrent Control change takes the right from
// the head's author too, readers set the head aside and its parents stand in
// for it, so the revision of this author's beneath it must be vouched for as
// well, or what it wrote would be lost although every device had read it.
func (s *session) takeoverHeads(sv *wsp.StateView, next *wsp.Control, resource string) ([]digest.Digest, error) {
	trusted, err := s.trustedHeads(sv)
	if err != nil {
		return nil, err
	}
	losing := losingWriters(next, resource)
	covered := map[signing.DeviceID]map[digest.Digest]bool{}
	var heads []digest.Digest
	for _, rev := range descendantsFirst(sv, trusted) {
		h := viewState(sv, rev)
		if h == nil || covered[h.Author][rev] || !sv.Compacted.Mergeable(rev) {
			continue
		}
		lost, err := losing(h.Author)
		if err != nil || !lost {
			if err != nil {
				return nil, err
			}
			continue
		}
		current, err := s.headCurrent(h)
		if err != nil {
			return nil, err
		}
		if !current {
			continue
		}
		heads = append(heads, rev)
		if covered[h.Author] == nil {
			covered[h.Author] = map[digest.Digest]bool{}
		}
		for a := range sv.Graph.Ancestors(rev) {
			covered[h.Author][a] = true
		}
	}
	return heads, nil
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

// descendantsFirst lists the trusted heads and every revision of their
// history the view holds, each before its parents.
func descendantsFirst(sv *wsp.StateView, heads []*wsp.VerifiedState) []digest.Digest {
	var post []digest.Digest
	done := map[digest.Digest]bool{}
	type frame struct {
		rev  digest.Digest
		next int
	}
	for _, h := range heads {
		if done[h.Digest] {
			continue
		}
		done[h.Digest] = true
		stack := []frame{{rev: h.Digest}}
		for len(stack) > 0 {
			top := &stack[len(stack)-1]
			parents := sv.Graph.Parents(top.rev)
			if top.next < len(parents) {
				p := parents[top.next]
				top.next++
				if !done[p] && viewState(sv, p) != nil {
					done[p] = true
					stack = append(stack, frame{rev: p})
				}
				continue
			}
			post = append(post, top.rev)
			stack = stack[:len(stack)-1]
		}
	}
	slices.Reverse(post)
	return post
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
