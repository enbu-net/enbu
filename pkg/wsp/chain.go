package wsp

import (
	"context"
	"crypto/sha512"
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
	// memo, when LoadControlWith built the view, remembers the resource
	// views LoadStates builds on it, under memoKey (see ControlMemo).
	memo    *ControlMemo
	memoKey [sha512.Size384]byte
	partial bool // storage failed to produce a listed Control; not remembered
	usage   Usage
	// objects are where verified Controls and key bundles are remembered.
	objects *Verifieds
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
		unjoinable, err := v.Unjoinable()
		if err != nil {
			return nil, err
		}
		return nil, &ForkError{Heads: v.Heads, Unjoinable: unjoinable}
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
		return nil, invalid(msgTrustedGenesis, err)
	}
	// List first: a cache in front of storage answers only for listed revisions,
	// and the genesis is normally one of them.
	revs, err := store.Discover(ctx, storage.KindControl, "")
	if err != nil {
		return nil, err
	}
	return l.loadControl(ctx, store, nil, workspace, genesis, cp, revs)
}

// loadControl is LoadControl on the Controls revs storage listed.
func (l Limits) loadControl(ctx context.Context, store storage.Store, memo *ControlMemo, workspace string, genesis digest.Digest, cp, revs []digest.Digest) (*ControlView, error) {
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
	view := &ControlView{Workspace: workspace, Genesis: genesis, limits: l, verified: map[digest.Digest]*Verified{genesis: root}, objects: verifiedsOf(memo)}
	queue := append([]digest.Digest(nil), revs...)
	sortDigests(queue)
	ld := &controlLoad{limits: l, workspace: workspace, objects: view.objects, heads: newHeadBatches(store, storage.KindControl, "", queue),
		pending: map[digest.Digest]*pendingControl{}, total: len(genesisBlob), tried: map[digest.Digest]bool{genesis: true}}
	if err := ld.fetch(ctx, queue); err != nil {
		return nil, err
	}
	view.partial = ld.missed
	view.usage = Usage{Controls: max(len(revs), len(ld.tried)), MaxControls: l.controls(), Bytes: ld.total, MaxBytes: l.controlBytes()}
	if err := view.accept(ld.pending, acceptedBefore(cp, ld.pending)); err != nil {
		return nil, err
	}
	view.findHeads()
	for _, d := range cp {
		if _, ok := view.verified[d]; !ok {
			return nil, fmt.Errorf("%w: accepted control %s is missing from storage", ErrRollback, d)
		}
	}
	return view, nil
}

// controlLoad is what one LoadControl fetched so far.
type controlLoad struct {
	limits    Limits
	workspace string
	heads     *headBatches
	pending   map[digest.Digest]*pendingControl
	tried     map[digest.Digest]bool
	total     int
	missed    bool // a listed Control could not be fetched
	objects   *Verifieds
}

// fetch fetches the Controls of queue and their ancestors into pending.
// Traverse once in a stable order. Rejected/missing refs consume the work
// budget too, and must not be fetched again through another parent edge.
func (ld *controlLoad) fetch(ctx context.Context, queue []digest.Digest) error {
	l := ld.limits
	for len(queue) > 0 {
		rev := queue[0]
		queue = queue[1:]
		if ld.tried[rev] {
			continue
		}
		if len(ld.tried) >= l.controls() {
			return invalid(msgControlTooLarge)
		}
		ld.tried[rev] = true
		blob, err := ld.heads.fetch(ctx, rev, l.controls()-len(ld.tried)+1, func(d digest.Digest) bool { return ld.tried[d] })
		switch {
		case errors.Is(err, storage.ErrNotFound), errors.Is(err, storage.ErrCorrupt):
			ld.missed = true
			continue // listed but damaged/unavailable: it carries no authority
		case err != nil:
			return err
		}
		if len(blob) > l.controlBytes()-ld.total {
			return invalid(msgControlTooLarge)
		}
		ld.total += len(blob)
		// Parents omitted by discovery can still be fetched by their digest.
		queue = append(queue, ld.take(rev, blob)...)
	}
	return nil
}

// take adds the Control rev, stored as blob, to pending when it can be one
// of this workspace, and returns its parents.
func (ld *controlLoad) take(rev digest.Digest, blob []byte) []digest.Digest {
	// Storage still shows every Control a load uses, so it reads the same;
	// only checking again what this process verified is skipped.
	if v := ld.objects.control(rev); v != nil && v.Workspace == ld.workspace {
		ld.pending[rev] = &pendingControl{body: controlBody{Parents: v.Parents}, cached: v}
		return v.Parents
	}
	s, err := DecodeSigned(blob)
	if err != nil {
		return nil
	}
	b, err := decodeBody(s.Body)
	if err != nil || b.Workspace != ld.workspace || len(b.Parents) == 0 || !sortedUnique(b.Parents, compareDigests) {
		return nil
	}
	ld.pending[rev] = &pendingControl{blob: blob, body: b}
	return b.Parents
}

// acceptedBefore are the Controls of pending up to cp, the heads this device
// accepted before. This device verified every one of them: checking them
// again on every load would cost a policy evaluation per Control, which a
// team of a thousand makes minutes. They are the same bytes, since storage
// returns a head only under its digest, so only their content is rebuilt.
func acceptedBefore(cp []digest.Digest, pending map[digest.Digest]*pendingControl) map[digest.Digest]bool {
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
	return accepted
}

// accept verifies the Controls of pending whose parents are all verified,
// until nothing changes.
func (v *ControlView) accept(pending map[digest.Digest]*pendingControl, accepted map[digest.Digest]bool) error {
	for progress := true; progress; {
		progress = false
		for rev, p := range pending {
			parents, ready := v.parentsOf(p.body.Parents)
			if !ready {
				continue
			}
			delete(pending, rev)
			progress = true
			verified, err := v.verifyPending(rev, p, parents, accepted[rev])
			if errors.Is(err, errUnverified) {
				continue
			}
			if err != nil {
				return err
			}
			v.verified[rev] = verified
		}
	}
	return nil
}

// parentsOf are the verified Controls of digests, or false when one is not
// verified.
func (v *ControlView) parentsOf(digests []digest.Digest) ([]*Verified, bool) {
	parents := make([]*Verified, 0, len(digests))
	for _, d := range digests {
		pv, ok := v.verified[d]
		if !ok {
			return nil, false
		}
		parents = append(parents, pv)
	}
	return parents, true
}

// errUnverified is a Control that does not verify: it carries no authority.
var errUnverified = errors.New("control does not verify")

// verifyPending is the Control rev, whose parents are verified, or
// errUnverified. An evaluation that ran out
// of time decides nothing, so it fails the load instead of dropping rev.
// One this device accepted before is only rebuilt.
func (v *ControlView) verifyPending(rev digest.Digest, p *pendingControl, parents []*Verified, accepted bool) (*Verified, error) {
	if p.cached != nil {
		return p.cached, nil
	}
	if accepted {
		if c, err := applyControl(&parents[0].Control, &p.body); err == nil {
			out := &Verified{Control: c, Digest: rev}
			v.objectsOrProcess().rememberControl(out)
			return out, nil
		}
	}
	out, err := VerifyChild(parents, p.blob, v.Get)
	if err != nil {
		if timedOut(err) {
			return nil, err
		}
		return nil, errUnverified
	}
	if out.Digest != rev {
		return nil, errUnverified
	}
	v.objectsOrProcess().rememberControl(out)
	return out, nil
}

// findHeads sets Heads: the verified Controls no verified Control names as a
// parent.
func (v *ControlView) findHeads() {
	childOf := map[digest.Digest]bool{}
	for _, c := range v.verified {
		for _, p := range c.Parents {
			childOf[p] = true
		}
	}
	for d, c := range v.verified {
		if !childOf[d] {
			v.Heads = append(v.Heads, c)
		}
	}
	sortVerified(v.Heads)
}

func sortVerified(vs []*Verified) {
	for i := 1; i < len(vs); i++ {
		for j := i; j > 0 && vs[j].Digest < vs[j-1].Digest; j-- {
			vs[j], vs[j-1] = vs[j-1], vs[j]
		}
	}
}

const msgControlTooLarge = "control DAG is too large"
