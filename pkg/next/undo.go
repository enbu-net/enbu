package next

import (
	"errors"
	"slices"

	wire "github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// A direct parent is kept only for an explicit soft deletion or two
// sibling versions. No general copy of the version graph is retained.
const (
	retainedParents = 1024
	retainedBytes   = 8 << 20
)

type prior struct {
	_     struct{} `cbor:",toarray"`
	Token string
	Row   []byte
	Life  int
}

func (p *prior) value(s Scope, id wire.ArtifactID) (*wire.ArtifactValue, error) {
	if p == nil || p.Life < 1 || p.Life > window+1 || len(p.Token) != 64 || len(p.Row) > 2*inlineLimit {
		return nil, ErrInvalid
	}
	rows, err := wire.DecodeSnapshot(p.Row, budget())
	if err != nil || len(rows) != 1 || rows[0].Previous != nil || rows[0].Version.Artifact != id {
		return nil, ErrInvalid
	}
	x := rows[0].Value
	if x == nil || !validFile(x.Metadata.Name) || fileID(s, x.Metadata.Name) != id {
		return nil, ErrInvalid
	}
	d, err := descriptor(x)
	if d != nil {
		clear(d.Key)
	} else if !errors.Is(err, errInline) {
		return nil, ErrInvalid
	}
	return x, nil
}

func (v *view) checkHistory() error {
	if len(v.snap.History) > retainedParents {
		return ErrInvalid
	}
	used := 0
	for id, p := range v.snap.History {
		if p == nil {
			return ErrInvalid
		}
		used += len(p.Row)
		if used > retainedBytes {
			return ErrInvalid
		}
		x, err := p.value(v.scope, id)
		if err != nil {
			return err
		}
		d, _ := descriptor(x)
		wipe(x)
		if d != nil {
			clear(d.Key)
			if d.Generation < v.snap.Rotation.Minimum || d.Generation > v.snap.Rotation.Generation {
				return ErrInvalid
			}
		}
	}
	return nil
}

func (v *view) track(xs []*change) {
	v.past = map[wire.VersionID]*wire.SnapshotCandidate{}
	v.wanted = map[wire.VersionID]bool{}
	v.parents = map[wire.VersionID]wire.VersionID{}
	for _, x := range xs {
		for i := range x.edits {
			e := &x.edits[i]
			if len(e.Observed) != 1 {
				continue
			}
			k := e.Observed[0]
			if _, seen := v.wanted[k]; seen || e.Base != nil {
				v.wanted[k] = true
			} else {
				v.wanted[k] = false
			}
		}
	}
}

func (v *view) remember() {
	defer func() {
		for _, x := range v.past {
			wipe(x.Value)
		}
		v.past = nil
		v.parents = nil
		v.wanted = nil
	}()
	if len(v.past) == 0 && len(v.snap.History) == 0 {
		return
	}
	if v.snap.History == nil {
		v.snap.History = map[wire.ArtifactID]*prior{}
	}
	affected := map[wire.ArtifactID][]wire.VersionID{}
	for k := range v.past {
		affected[k.Artifact] = nil
	}
	for id := range v.snap.History {
		affected[id] = nil
	}
	for k := range v.live {
		if _, ok := affected[k.Artifact]; ok {
			affected[k.Artifact] = append(affected[k.Artifact], k)
		}
	}
	for _, id := range ordered(affected) {
		heads := affected[id]
		if len(heads) == 0 {
			continue
		}
		slices.SortFunc(heads, order)
		key := token(heads)
		if p := v.snap.History[id]; p != nil {
			if p.Token == key {
				continue
			}
			v.evict(id, p)
		}
		v.keepParent(id, heads, key)
	}
}

// Duplicate recyclable deletes of the same version share one undo record.
// All heads must agree on the same parent and kind, so a concurrent edit or
// hard deletion cannot be hidden by a deletion-only view.
func (v *view) retainParent(heads []wire.VersionID, parent wire.VersionID) bool {
	deleted := v.live[heads[0]].Value == nil
	if !deleted && len(heads) != 2 {
		return false
	}
	for _, h := range heads {
		if p, ok := v.parents[h]; !ok || p != parent || (v.live[h].Value == nil) != deleted {
			return false
		}
	}
	return true
}

func (v *view) keepParent(id wire.ArtifactID, heads []wire.VersionID, key string) {
	parent, ok := v.parents[heads[0]]
	if !ok || !v.retainParent(heads, parent) {
		return
	}
	row := v.past[parent]
	if row == nil || row.Value == nil {
		return
	}
	raw, err := wire.EncodeSnapshot([]wire.SnapshotCandidate{*row}, budget())
	if err != nil || len(raw) > 2*inlineLimit {
		clear(raw)
		return
	}
	// A few large inline values must not make a snapshot unpublishable.
	total := len(raw)
	for _, p := range v.snap.History {
		total += len(p.Row)
	}
	for len(v.snap.History) >= retainedParents || total > retainedBytes {
		// Stable eviction even when concurrent records arrived in another order.
		ids := ordered(v.snap.History)
		victim := ids[0]
		for _, k := range ids[1:] {
			if v.snap.History[k].Life < v.snap.History[victim].Life {
				victim = k
			}
		}
		total -= len(v.snap.History[victim].Row)
		v.evict(victim, v.snap.History[victim])
	}
	v.snap.History[id] = &prior{Token: key, Row: raw, Life: window + 1}
}

func (v *view) evict(id wire.ArtifactID, p *prior) {
	x, _ := p.value(v.scope, id)
	v.retired = append(v.retired, chunks(v.scope, x)...)
	wipe(x)
	clear(p.Row)
	delete(v.snap.History, id)
}

func (v *view) expire(all bool) {
	for id, p := range v.snap.History {
		if all || p.Life <= 1 {
			v.evict(id, p)
		} else {
			p.Life--
		}
	}
}

func (v *view) retainHistory(keep map[string]bool) {
	for id, p := range v.snap.History {
		x, _ := p.value(v.scope, id)
		for _, k := range chunks(v.scope, x) {
			keep[k] = true
			keep[rangeBase(k)] = true
		}
		wipe(x)
	}
}
