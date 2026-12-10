package wsp

import (
	"context"
	"errors"
	"slices"

	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/opencontainers/go-digest"
)

// MergeKeeping is Merge with the branches of keep, heads that Merge discards,
// counted as standing. It only takes the union: when that does not decide,
// it fails rather than fall back to what every head keeps, since keeping a
// branch is the resolver's choice and the plain merge remains.
func MergeKeeping(heads []*Verified, get func(digest.Digest) (*Verified, bool), keep []digest.Digest) (Control, error) {
	merged, _, err := mergeJoin(heads, get, keep)
	return merged, err
}

// joined says which history of a merge counts: the base and the heads whose
// branches stand, or every head when none does.
type joined struct {
	base   digest.Digest
	counts []bool // by head
}

func mergeJoin(heads []*Verified, get func(digest.Digest) (*Verified, bool), keep []digest.Digest) (Control, joined, error) {
	m, err := mergeBranches(heads, get, keep)
	if err != nil {
		return Control{}, joined{}, err
	}
	base, effective, stands := m.base, m.effective, m.stands
	if slices.Contains(stands, true) {
		merged := union(&base.Control, effective, m.superseded)
		err := checkJoin(effective, &merged)
		if err == nil {
			return merged, joined{base: base.Digest, counts: stands}, nil
		}
		if len(keep) > 0 {
			return Control{}, joined{}, err
		}
	}
	// Keep what every counting branch keeps: the standing heads and the base
	// for each discarded one, or every head when none stands. A discarded
	// branch removes nobody while some branch stands.
	counting, counts := effective, stands
	if !slices.Contains(stands, true) {
		counting, counts = make([]Control, len(heads)), make([]bool, len(heads))
		for i, h := range heads {
			counting[i], counts[i] = h.Control, true
		}
	}
	merged := intersection(&base.Control, counting)
	if err := checkJoin(counting, &merged); err != nil {
		return Control{}, joined{}, err
	}
	return merged, joined{base: base.Digest, counts: counts}, nil
}

// CountedParents returns the Controls through which the history of c counts
// (countedParents).
func (v *ControlView) CountedParents(c *Verified) []digest.Digest { return v.countedParents(c) }

// countedParents returns the Controls through which the history of c counts:
// its parent, or for a resolution the base and the heads whose branches
// stand (every head when none does). A discarded branch changed nothing, so
// a removal on it, such as one a removed admin forked from an older Control,
// does not break anyone's membership or right to write (MembershipUnbroken,
// Since).
func (v *ControlView) countedParents(c *Verified) []digest.Digest {
	if len(c.Parents) < 2 {
		return c.Parents
	}
	if cached, ok := v.counted.Load(c.Digest); ok {
		if out, ok := cached.([]digest.Digest); ok {
			return out
		}
	}
	out := c.Parents
	heads := make([]*Verified, 0, len(c.Parents))
	for _, p := range c.Parents {
		if h, ok := v.Get(p); ok {
			heads = append(heads, h)
		}
	}
	if len(heads) == len(c.Parents) {
		if _, j, err := mergeJoin(heads, v.Get, c.Kept); err == nil {
			out = []digest.Digest{j.base}
			for i, h := range heads {
				if j.counts[i] {
					out = append(out, h.Digest)
				}
			}
		}
	}
	v.counted.Store(c.Digest, out)
	return out
}

// branches returns the ancestors of each head, their merge base and the
// base's ancestors.
func branches(heads []*Verified, get func(digest.Digest) (*Verified, bool)) ([]map[digest.Digest]*Verified, *Verified, map[digest.Digest]*Verified, error) {
	if len(heads) < 2 {
		return nil, nil, nil, invalid("a merge needs at least two heads")
	}
	ancestors := make([]map[digest.Digest]*Verified, len(heads))
	for i, h := range heads {
		a, err := controlAncestors(h, get)
		if err != nil {
			return nil, nil, nil, err
		}
		ancestors[i] = a
	}
	base := mergeBase(ancestors)
	if base == nil {
		return nil, nil, nil, invalid("the competing controls share no ancestor")
	}
	baseAncestors, err := controlAncestors(base, get)
	if err != nil {
		return nil, nil, nil, err
	}
	return ancestors, base, baseAncestors, nil
}

// KeepAccepted returns the heads of a forked view that the merge discards but
// whose branch holds a Control of cp, the heads this device accepted before:
// what a resolution by this device keeps (MergeKeeping). A device that took a
// branch first keeps it, so a device that lost its role cannot void that
// branch by forking from an older Control. It returns nil when there is
// nothing to keep, or when cp touches every discarded branch. Keeping only
// matters when two or more branches are discarded, as when two admins removed
// each other: a device that saw them all at once keeps none, like the plain
// merge. With one discarded branch the standing ones already decide, and its
// author was removed or lost a base role on them, so the removal wins
// whatever this device saw first.
func (v *ControlView) KeepAccepted(cp []digest.Digest) []digest.Digest {
	if !v.Forked() || len(cp) == 0 {
		return nil
	}
	ancestors, base, baseAncestors, err := branches(v.Heads, v.Get)
	if err != nil {
		return nil
	}
	var keep []digest.Digest
	discarded := 0
	for i, h := range v.Heads {
		if branchStands(i, v.Heads, ancestors[i], baseAncestors, base) {
			continue
		}
		discarded++
		if slices.ContainsFunc(cp, func(d digest.Digest) bool { return ancestors[i][d] != nil && baseAncestors[d] == nil }) {
			keep = append(keep, h.Digest)
		}
	}
	if len(keep) == discarded {
		return nil
	}
	return keep // Heads are sorted, so keep is too
}

// Unjoinable reports whether the view forked and no principal of any head may
// join every head, as when the only two admins removed each other: no device
// can ever resolve it, so the workspace has to be founded again.
func (v *ControlView) Unjoinable() (bool, error) {
	if !v.Forked() {
		return false, nil
	}
	seen := map[signing.DeviceID]bool{}
	for _, h := range v.Heads {
		for _, p := range h.Principals {
			if seen[p.ID] {
				continue
			}
			seen[p.ID] = true
			ok, err := v.CanResolve(p.ID)
			if ok || err != nil {
				return false, err
			}
		}
	}
	return true, nil
}

// ResolveFork publishes the Control that joins every head of a forked view:
// their 3-way merge, keeping the discarded branches of keep (KeepAccepted).
// When keeping them does not decide, it publishes the plain Merge. signer
// must be allowed to change the policy of every head (CanResolve).
func ResolveFork(ctx context.Context, store storage.Store, view *ControlView, signer signing.Signer, keep []digest.Digest) (*Verified, error) {
	if !view.Forked() {
		return nil, errors.New("the workspace control is not forked")
	}
	author := signer.Public().DeviceID()
	ok, err := view.CanResolve(author)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrNotAllowed
	}
	next := Control{Workspace: view.Workspace, Author: author}
	var maxHeight uint64
	for _, h := range view.Heads {
		next.Parents = append(next.Parents, h.Digest)
		maxHeight = max(maxHeight, h.Height)
	}
	sortDigests(next.Parents)
	next.Height = maxHeight + 1
	merged, err := MergeKeeping(view.Heads, view.Get, keep)
	if err != nil && len(keep) > 0 {
		keep = nil
		merged, err = Merge(view.Heads, view.Get)
	}
	if err != nil {
		return nil, err
	}
	next.Principals, next.Bindings, next.Envs, next.Policy, next.Compactions, next.Storage = merged.Principals, merged.Bindings, merged.Envs, merged.Policy, merged.Compactions, merged.Storage
	next.Successor = merged.Successor
	next.Kept = slices.Clone(keep)
	return publishChild(ctx, store, view, view.Heads, &next, signer)
}

// validateKept requires Kept to be sorted, unique parents of a resolution.
func (c *Control) validateKept() error {
	if len(c.Kept) == 0 {
		return nil
	}
	if len(c.Parents) < 2 {
		return invalid("only a resolution keeps branches")
	}
	for i, d := range c.Kept {
		if i > 0 && c.Kept[i-1] >= d {
			return invalid("kept heads must be sorted and unique")
		}
		if !slices.Contains(c.Parents, d) {
			return invalid("kept head %s is not a parent", d)
		}
	}
	if len(c.Kept) == len(c.Parents) {
		return invalid("a resolution cannot keep every parent")
	}
	return nil
}
