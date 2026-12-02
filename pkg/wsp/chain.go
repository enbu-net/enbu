package wsp

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"

	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/opencontainers/go-digest"
)

// ErrControlFork marks a Control DAG with more than one head. Nothing proceeds
// until a device that may change the policy of every head publishes a
// resolution Control.
var ErrControlFork = errors.New("workspace control forked")

// ErrNotAllowed marks a Control change the head's policy does not let the
// signer make.
var ErrNotAllowed = errors.New("the workspace policy does not allow this change")

// ForkError carries the competing heads so an admin can resolve them.
// Unjoinable reports that no principal may resolve them (ControlView.Unjoinable).
type ForkError struct {
	Heads      []*Verified
	Unjoinable bool
}

func (e *ForkError) Error() string {
	if e.Unjoinable {
		return fmt.Sprintf("%v: %d competing heads that no principal may join", ErrControlFork, len(e.Heads))
	}
	return fmt.Sprintf("%v: %d competing heads; an admin must resolve the fork", ErrControlFork, len(e.Heads))
}

func (e *ForkError) Is(target error) bool { return target == ErrControlFork }

// ControlView is the verified Control DAG as storage currently shows it.
type ControlView struct {
	Workspace  string
	Genesis    digest.Digest
	Heads      []*Verified // sorted by digest
	verified   map[digest.Digest]*Verified
	limits     Limits   // what loads against this view may read
	membership sync.Map // immutable view: membershipQuery -> bool
	counted    sync.Map // resolution digest -> []digest.Digest (countedParents)
}

// Get returns a verified Control of the DAG by digest.
func (v *ControlView) Get(d digest.Digest) (*Verified, bool) {
	c, ok := v.verified[d]
	return c, ok
}

// Digests lists every verified Control, which an accepted checkpoint must stay inside.
func (v *ControlView) Digests() []digest.Digest {
	out := make([]digest.Digest, 0, len(v.verified))
	for d := range v.verified {
		out = append(out, d)
	}
	sortDigests(out)
	return out
}

// Forked reports whether the DAG has competing heads.
func (v *ControlView) Forked() bool { return len(v.Heads) > 1 }

// Head returns the single head, or a *ForkError when the DAG forked.
func (v *ControlView) Head() (*Verified, error) {
	if v.Forked() {
		return nil, &ForkError{Heads: v.Heads, Unjoinable: v.Unjoinable()}
	}
	return v.Heads[0], nil
}

type pendingControl struct {
	blob   []byte
	body   controlBody
	cached *Verified // a Control this process verified before
}

// LoadControl reads and verifies the Control DAG of a workspace.
//
// genesis is the trusted digest from bootstrap information; it is fetched by
// digest, never discovered. Every other Control is accepted only when all its
// parents are, so objects an outsider published without authority are ignored.
// cp, if not nil, holds the heads this client accepted before; each must still
// be part of the DAG, otherwise storage hid something it showed us earlier.
func LoadControl(ctx context.Context, store storage.Store, workspace string, genesis digest.Digest, cp []digest.Digest) (*ControlView, error) {
	return Limits{}.LoadControl(ctx, store, workspace, genesis, cp)
}

// LoadControl is LoadControl within l.
func (l Limits) LoadControl(ctx context.Context, store storage.Store, workspace string, genesis digest.Digest, cp []digest.Digest) (*ControlView, error) {
	if err := validDigest(genesis); err != nil {
		return nil, invalid("trusted genesis digest: %v", err)
	}
	// List first: a cache in front of storage answers only for listed revisions,
	// and the genesis is normally one of them.
	revs, err := store.Discover(ctx, storage.KindControl, "")
	if err != nil {
		return nil, err
	}
	if len(revs) > l.controls() {
		return nil, invalid(msgControlTooLarge)
	}
	genesisBlob, err := store.FetchHead(ctx, storage.KindControl, "", genesis)
	if err != nil {
		return nil, fmt.Errorf("reading genesis control: %w", err)
	}
	if len(genesisBlob) > l.controlBytes() {
		return nil, invalid(msgControlTooLarge)
	}
	root, err := VerifyGenesis(workspace, genesisBlob, genesis)
	if err != nil {
		return nil, err
	}
	view := &ControlView{Workspace: workspace, Genesis: genesis, limits: l, verified: map[digest.Digest]*Verified{genesis: root}}
	pending := map[digest.Digest]pendingControl{}
	total := len(genesisBlob)
	tried := map[digest.Digest]bool{genesis: true}
	queue := append([]digest.Digest(nil), revs...)
	sortDigests(queue)
	heads := newHeadBatches(store, storage.KindControl, "", queue)
	// Traverse once in a stable order. Rejected/missing refs consume the work
	// budget too, and must not be fetched again through another parent edge.
	for len(queue) > 0 {
		rev := queue[0]
		queue = queue[1:]
		if tried[rev] {
			continue
		}
		if len(tried) >= l.controls() {
			return nil, invalid(msgControlTooLarge)
		}
		tried[rev] = true
		blob, err := heads.fetch(ctx, rev, l.controls()-len(tried)+1, func(d digest.Digest) bool { return tried[d] })
		switch {
		case errors.Is(err, storage.ErrNotFound), errors.Is(err, storage.ErrCorrupt):
			continue // listed but damaged/unavailable: it carries no authority
		case err != nil:
			return nil, err
		}
		if len(blob) > l.controlBytes()-total {
			return nil, invalid(msgControlTooLarge)
		}
		total += len(blob)
		// Storage still shows every Control a load uses, so it reads the
		// same; only checking again what this process verified is skipped.
		if v := cachedControl(rev); v != nil && v.Workspace == workspace {
			pending[rev] = pendingControl{body: controlBody{Parents: v.Parents}, cached: v}
			queue = append(queue, v.Parents...)
			continue
		}
		s, err := DecodeSigned(blob)
		if err != nil {
			continue
		}
		b, err := decodeBody(s.Body)
		if err != nil || b.Workspace != workspace || len(b.Parents) == 0 || !sortedUnique(b.Parents, compareDigests) {
			continue
		}
		pending[rev] = pendingControl{blob: blob, body: b}
		// Parents omitted by discovery can still be fetched by their digest.
		queue = append(queue, b.Parents...)
	}
	// This device verified every Control up to the heads it accepted before:
	// checking them again on every load would cost a policy evaluation per
	// Control, which a team of a thousand makes minutes. They are the same
	// bytes, since storage returns a head only under its digest, so only
	// their content is rebuilt.
	accepted := map[digest.Digest]bool{}
	for walk := slices.Clone(cp); len(walk) > 0; {
		d := walk[len(walk)-1]
		walk = walk[:len(walk)-1]
		if accepted[d] {
			continue
		}
		accepted[d] = true
		if p, ok := pending[d]; ok {
			walk = append(walk, p.body.Parents...)
		}
	}
	// Accept Controls whose parents are all accepted, until nothing changes.
	for progress := true; progress; {
		progress = false
		for rev, p := range pending {
			parents := make([]*Verified, 0, len(p.body.Parents))
			ready := true
			for _, parent := range p.body.Parents {
				pv, ok := view.verified[parent]
				if !ok {
					ready = false
					break
				}
				parents = append(parents, pv)
			}
			if !ready {
				continue
			}
			delete(pending, rev)
			progress = true
			if p.cached != nil {
				view.verified[rev] = p.cached
				continue
			}
			if accepted[rev] {
				if c, err := applyControl(&parents[0].Control, p.body); err == nil {
					v := &Verified{Control: c, Digest: rev}
					view.verified[rev] = v
					rememberControl(v)
					continue
				}
			}
			if v, err := VerifyChild(parents, p.blob, view.Get); err == nil && v.Digest == rev {
				view.verified[rev] = v
				rememberControl(v)
			}
		}
	}
	childOf := map[digest.Digest]bool{}
	for _, v := range view.verified {
		for _, p := range v.Parents {
			childOf[p] = true
		}
	}
	for d, v := range view.verified {
		if !childOf[d] {
			view.Heads = append(view.Heads, v)
		}
	}
	sortVerified(view.Heads)
	for _, d := range cp {
		if _, ok := view.verified[d]; !ok {
			return nil, fmt.Errorf("%w: accepted control %s is missing from storage", ErrRollback, d)
		}
	}
	return view, nil
}

func sortVerified(vs []*Verified) {
	for i := 1; i < len(vs); i++ {
		for j := i; j > 0 && vs[j].Digest < vs[j-1].Digest; j-- {
			vs[j], vs[j-1] = vs[j-1], vs[j]
		}
	}
}

const msgControlTooLarge = "control DAG is too large"
