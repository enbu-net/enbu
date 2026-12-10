package app

import (
	"context"
	"fmt"
	"slices"

	"github.com/opencontainers/go-digest"
)

// quarantineRemovalStates is the recovery path for a resource whose current
// heads exceed a deterministic merge bound. The explicit member-removal action
// is the administrator's review boundary: only revisions signed by that target
// are set aside, and every remaining trusted head is still merged and accepted.
func (s *session) quarantineRemovalStates(ctx context.Context, resource string, removal *memberRemoval) error {
	sv, err := s.loadResourceWith(ctx, resource, true)
	if err != nil {
		return err
	}
	if err := checkRemovalMetadata(sv); err != nil {
		return err
	}
	current, err := s.trustedHeads(sv)
	if err != nil {
		return err
	}
	quarantined := map[digest.Digest]bool{}
	for rev, st := range sv.States {
		if st.Author == removal.device {
			quarantined[rev] = true
		}
	}
	if len(quarantined) == 0 {
		return fmt.Errorf("over-budget resource %s has no revision by the member being removed", resource)
	}
	if s.quarantined == nil {
		s.quarantined = map[string]map[digest.Digest]bool{}
	}
	s.quarantined[resource] = quarantined
	if removal.quarantined == nil {
		removal.quarantined = map[string][]digest.Digest{}
	}
	for _, head := range current {
		if quarantined[head.Digest] {
			removal.quarantined[resource] = append(removal.quarantined[resource], head.Digest)
		}
	}
	slices.Sort(removal.quarantined[resource])
	removal.quarantined[resource] = slices.Compact(removal.quarantined[resource])
	heads, err := s.trustedHeads(sv)
	if err != nil {
		return err
	}
	if len(heads) > 0 {
		if _, err := s.mergeResourceHeads(ctx, resource, sv, heads, nil); err != nil {
			return err
		}
	}
	digests := make([]digest.Digest, len(heads))
	for i, head := range heads {
		digests[i] = head.Digest
	}
	return s.cps.AcceptStates(ctx, resource, sv.Graph, sv.Compacted.Excuses, digests, s.head.Digest)
}
