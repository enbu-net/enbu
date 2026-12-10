package app

import (
	"context"
	"errors"
	"maps"
	"slices"

	agecrypto "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/environment"
	"github.com/enbu-net/enbu/pkg/merge"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

// settleSubsumed settles a conflict when exactly one of its values w accounts
// for every other: each head j holding another value meets a head i holding w
// that either merges with j alone to w (j's value is one i changed since
// their merge base), or descends from a revision j lacks that held j's value
// (i made the same change as j and changed the key again after it). Left
// alone, whether such a conflict shows would depend on which merges happen to
// sit between the heads: a later merge of j with that revision agrees with it
// and drops the conflict without anyone choosing. merged and plains are
// exploded; the conflicts left are returned.
func (s *session) settleSubsumed(ctx context.Context, decryptor *resourceDecryptor, sv *wsp.StateView, heads []*wsp.VerifiedState, plains []map[string]string, merged map[string]string, conflicts []merge.Conflict) ([]merge.Conflict, error) {
	if len(conflicts) == 0 {
		return conflicts, nil
	}
	p := &pastValues{s: s, decryptor: decryptor, sv: sv, heads: heads, plains: plains, contents: map[digest.Digest]map[string]string{}, pairs: map[[2]int]pairMerge{}}
	for _, head := range heads {
		p.ancestors = append(p.ancestors, sv.Graph.Ancestors(head.Digest))
	}
	kept := conflicts[:0]
	for _, c := range conflicts {
		v, ok, err := p.settle(ctx, c.Key)
		if err != nil && !errors.Is(err, errUnreadableRevision) {
			return nil, err
		}
		// A revision this device cannot open, such as one from before it
		// joined, leaves the conflict as it is.
		if err != nil || !ok {
			kept = append(kept, c)
			continue
		}
		if v.Deleted {
			delete(merged, c.Key)
		} else {
			merged[c.Key] = v.Text
		}
	}
	return kept, nil
}

// errUnreadableRevision is a revision settleSubsumed looks into that this
// device cannot open.
var errUnreadableRevision = errors.New("a revision of the history cannot be opened here")

// pastValues looks into the history of the heads settleSubsumed settles,
// decrypting each revision and merging each pair of heads once.
type pastValues struct {
	s         *session
	decryptor *resourceDecryptor
	sv        *wsp.StateView
	heads     []*wsp.VerifiedState
	plains    []map[string]string
	ancestors []map[digest.Digest]bool
	contents  map[digest.Digest]map[string]string
	pairs     map[[2]int]pairMerge
}

// pairMerge is two heads merged on their own.
type pairMerge struct {
	out       map[string]string
	conflicts map[string]bool
}

// settle returns the one value of key that accounts for every other.
func (p *pastValues) settle(ctx context.Context, key string) (merge.Value, bool, error) {
	values := make([]merge.Value, len(p.plains))
	var distinct []merge.Value
	for i, plain := range p.plains {
		values[i] = valueOf(plain, key)
		if !slices.Contains(distinct, values[i]) {
			distinct = append(distinct, values[i])
		}
	}
	var winners []merge.Value
	for _, w := range distinct {
		ok, err := p.accounts(ctx, key, values, w)
		if err != nil {
			return merge.Value{}, false, err
		}
		if ok {
			winners = append(winners, w)
		}
	}
	if len(winners) != 1 {
		return merge.Value{}, false, nil
	}
	return winners[0], true, nil
}

// accounts reports whether every head holding another value than w meets a
// head holding w that took its value in.
func (p *pastValues) accounts(ctx context.Context, key string, values []merge.Value, w merge.Value) (bool, error) {
	for j := range values {
		if values[j] == w {
			continue
		}
		found := false
		for i := range values {
			if values[i] != w {
				continue
			}
			taken, err := p.takenIn(ctx, key, values[j], i, j)
			if err != nil {
				return false, err
			}
			if taken {
				found = true
				break
			}
		}
		if !found {
			return false, nil
		}
	}
	return true, nil
}

// takenIn reports whether head i took in head j's value v of key: merged on
// their own the two give i's value, or i descends from a revision j lacks
// that held v.
func (p *pastValues) takenIn(ctx context.Context, key string, v merge.Value, i, j int) (bool, error) {
	pair, err := p.pair(ctx, i, j)
	if err != nil {
		return false, err
	}
	if !pair.conflicts[key] && valueOf(pair.out, key) == valueOf(p.plains[i], key) {
		return true, nil
	}
	// In order, so that every device fetches alike.
	for _, rev := range slices.Sorted(maps.Keys(p.ancestors[i])) {
		if rev == p.heads[i].Digest || p.ancestors[j][rev] {
			continue
		}
		content, held, err := p.content(ctx, rev)
		if err != nil {
			return false, err
		}
		if held && valueOf(content, key) == v {
			return true, nil
		}
	}
	return false, nil
}

// pair merges heads i and j on their own, against their merge bases.
func (p *pastValues) pair(ctx context.Context, i, j int) (pairMerge, error) {
	k := [2]int{min(i, j), max(i, j)}
	if m, ok := p.pairs[k]; ok {
		return m, nil
	}
	two := []map[string]string{p.plains[k[0]], p.plains[k[1]]}
	refs := p.sv.Graph.MergeBases([]digest.Digest{p.heads[k[0]].Digest, p.heads[k[1]].Digest})
	bases, err := p.s.baseContents(ctx, p.decryptor, p.sv, refs, two)
	if err != nil {
		return pairMerge{}, err
	}
	for b := range bases {
		bases[b] = environment.Explode(bases[b])
	}
	out, conflicts := merge.MergeWith(bases, two, nil, environment.MergeFile)
	m := pairMerge{out: out, conflicts: map[string]bool{}}
	for _, c := range conflicts {
		m.conflicts[c.Key] = true
	}
	p.pairs[k] = m
	return m, nil
}

// content is rev exploded; held is false when storage no longer holds it.
func (p *pastValues) content(ctx context.Context, rev digest.Digest) (content map[string]string, held bool, err error) {
	if c, ok := p.contents[rev]; ok {
		return c, c != nil, nil
	}
	st, ok := p.sv.States[rev]
	if !ok {
		p.contents[rev] = nil
		return nil, false, nil
	}
	plain, err := p.decryptor.decrypt(ctx, st)
	if _, ok := errors.AsType[*agecrypto.NoIdentityMatchError](err); ok || errors.Is(err, errQuarantinedRevision) {
		return nil, false, errUnreadableRevision
	}
	if err != nil {
		return nil, false, err
	}
	content = environment.Explode(plain)
	p.contents[rev] = content
	return content, true, nil
}

func valueOf(m map[string]string, key string) merge.Value {
	if v, ok := m[key]; ok {
		return merge.Value{Text: v}
	}
	return merge.Value{Deleted: true}
}
