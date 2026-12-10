package app

import (
	"context"
	"errors"

	agecrypto "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/environment"
	"github.com/enbu-net/enbu/pkg/merge"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

// baseContents decrypts the merge bases refs of heads. After a criss-cross
// merge the bases are merged first, as git's recursive strategy does. Each base
// on its own would count a change only some bases contain as one the heads
// made, a conflict nobody caused. Bases that conflict themselves fall back to
// requiring agreement against each one.
func (s *session) baseContents(ctx context.Context, decryptor *resourceDecryptor, sv *wsp.StateView, refs []digest.Digest, heads []map[string]string) ([]map[string]string, error) {
	if len(refs) == 0 && len(sv.Graph.Missing()) > 0 {
		// Heads that share no revision the view holds, in a view whose
		// history a compaction cut, may share one that it deleted: a head
		// a compaction never saw, or one built on a floor it was removing.
		// An empty base would read a deletion on one side as unchanged.
		// Requiring agreement against every head as a possible base keeps
		// each differing value as a conflict for a person to settle.
		return heads, nil
	}
	if len(refs) > 1 {
		virtual, ok, err := s.virtualBaseWith(ctx, decryptor, sv, refs)
		if err != nil {
			return nil, err
		}
		if ok {
			return []map[string]string{virtual}, nil
		}
	}
	var bases []map[string]string
	for _, b := range refs {
		m, err := decryptor.decrypt(ctx, sv.States[b])
		if _, ok := errors.AsType[*agecrypto.NoIdentityMatchError](err); ok || errors.Is(err, errQuarantinedRevision) {
			// A new member can read current heads without having the key
			// for their pre-join base. Requiring agreement against every
			// head as a possible base preserves all differing values as
			// conflicts; an empty base could silently lose a deletion.
			bases = append(bases, heads...)
			continue
		}
		if err != nil {
			return nil, err
		}
		bases = append(bases, m)
	}
	return bases, nil
}

// nearerHeads compares, for merge.FoldWith, how much history a head at refs
// shares with heads already merged: by their common ancestors, so a head that
// only carried a value forward from a revision another head built on is merged
// with that head first, against that revision.
func nearerHeads(g *wsp.Graph, refs []digest.Digest) merge.Nearer {
	ancestors := make([]map[digest.Digest]bool, len(refs))
	for i, r := range refs {
		ancestors[i] = g.Ancestors(r)
	}
	common := func(merged []int, next int) map[digest.Digest]bool {
		out := map[digest.Digest]bool{}
		for d := range ancestors[next] {
			for _, m := range merged {
				if ancestors[m][d] {
					out[d] = true
					break
				}
			}
		}
		return out
	}
	return func(merged []int, x int, other []int, y int) bool {
		near, far := common(merged, x), common(other, y)
		if len(near) <= len(far) {
			return false
		}
		for d := range far {
			if !near[d] {
				return false
			}
		}
		return true
	}
}

func pick[T any](xs []T, indices []int) []T {
	out := make([]T, len(indices))
	for i, j := range indices {
		out[i] = xs[j]
	}
	return out
}

// errNoVirtualBase stops a fold whose inner bases cannot be merged.
var errNoVirtualBase = errors.New("no virtual base")

// virtualBase is the merged content of refs, merging their own bases the same
// way. ok is false when refs conflict or one of them cannot be decrypted.
func (s *session) virtualBase(ctx context.Context, sv *wsp.StateView, refs []digest.Digest) (map[string]string, bool, error) {
	return s.virtualBaseWith(ctx, newResourceDecryptor(s), sv, refs)
}

func (s *session) virtualBaseWith(ctx context.Context, decryptor *resourceDecryptor, sv *wsp.StateView, refs []digest.Digest) (map[string]string, bool, error) {
	contents := make([]map[string]string, len(refs))
	for i, ref := range refs {
		m, err := decryptor.decrypt(ctx, sv.States[ref])
		if _, ok := errors.AsType[*agecrypto.NoIdentityMatchError](err); ok || errors.Is(err, errQuarantinedRevision) {
			return nil, false, nil
		}
		if err != nil {
			return nil, false, err
		}
		contents[i] = m
	}
	if len(contents) == 1 {
		return contents[0], true, nil
	}
	// Merge the bases by variable, as the heads are: a line merge of two
	// .env files that changed neighboring variables would conflict.
	for i := range contents {
		contents[i] = environment.Explode(contents[i])
	}
	if len(contents) > merge.MaxFoldHeads {
		return nil, false, nil
	}
	// The bases are merged a ref at a time too, each against its own
	// bases with the refs merged before it.
	merged, conflicts, err := merge.FoldWith(contents, func(done []int, next int) ([]map[string]string, error) {
		inner := sv.Graph.MergeBasesBetween(pick(refs, done), refs[next])
		if len(inner) == 0 {
			return nil, nil
		}
		base, ok, err := s.virtualBaseWith(ctx, decryptor, sv, inner)
		if err == nil && !ok {
			err = errNoVirtualBase
		}
		if err != nil {
			return nil, err
		}
		return []map[string]string{environment.Explode(base)}, nil
	}, nearerHeads(sv.Graph, refs), nil, environment.MergeFile)
	if errors.Is(err, errNoVirtualBase) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	// Settled as a read of these revisions as heads would settle them.
	states := make([]*wsp.VerifiedState, len(refs))
	for i, ref := range refs {
		states[i] = sv.States[ref]
	}
	if conflicts, err = s.settleSubsumed(ctx, decryptor, sv, states, contents, merged, conflicts); err != nil {
		return nil, false, err
	}
	merged, conflicts = environment.Implode(merged, conflicts, contents)
	return merged, len(conflicts) == 0, nil
}

// parentsPresent reports whether storage still holds every parent of h.
func parentsPresent(sv *wsp.StateView, h *wsp.VerifiedState) bool {
	for _, p := range h.Parents {
		if _, ok := sv.States[p]; !ok {
			return false
		}
	}
	return true
}
