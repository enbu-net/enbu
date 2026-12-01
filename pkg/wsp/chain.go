package wsp

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"

	"github.com/enbu-net/enbu/pkg/policy"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/opencontainers/go-digest"
)

// maxControls bounds how many Controls one load reads, and maxControlBytes how
// many bytes it reads in total. Both are variables so tests can lower them.
var (
	maxControls     = 10000
	maxControlBytes = 32 << 20
)

// ErrControlFork marks a Control DAG with more than one head. Nothing proceeds
// until a device that may change the policy of every head publishes a
// resolution Control.
var ErrControlFork = errors.New("workspace control forked")

// ErrNotAllowed marks a Control change the head's policy does not let the
// signer make.
var ErrNotAllowed = errors.New("the workspace policy does not allow this change")

// ForkError carries the competing heads so an admin can resolve them.
type ForkError struct{ Heads []*Verified }

func (e *ForkError) Error() string {
	return fmt.Sprintf("%v: %d competing heads; an admin must resolve the fork", ErrControlFork, len(e.Heads))
}

func (e *ForkError) Is(target error) bool { return target == ErrControlFork }

// ControlView is the verified Control DAG as storage currently shows it.
type ControlView struct {
	Workspace  string
	Genesis    digest.Digest
	Heads      []*Verified // sorted by digest
	verified   map[digest.Digest]*Verified
	membership sync.Map // immutable view: membershipQuery -> bool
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
		return nil, &ForkError{Heads: v.Heads}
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
	if err := validDigest(genesis); err != nil {
		return nil, invalid("trusted genesis digest: %v", err)
	}
	// List first: a cache in front of storage answers only for listed revisions,
	// and the genesis is normally one of them.
	revs, err := store.Discover(ctx, storage.KindControl, "")
	if err != nil {
		return nil, err
	}
	if len(revs) > maxControls {
		return nil, invalid(msgControlTooLarge)
	}
	genesisBlob, err := store.FetchHead(ctx, storage.KindControl, "", genesis)
	if err != nil {
		return nil, fmt.Errorf("reading genesis control: %w", err)
	}
	if len(genesisBlob) > maxControlBytes {
		return nil, invalid(msgControlTooLarge)
	}
	root, err := VerifyGenesis(workspace, genesisBlob, genesis)
	if err != nil {
		return nil, err
	}
	view := &ControlView{Workspace: workspace, Genesis: genesis, verified: map[digest.Digest]*Verified{genesis: root}}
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
		if len(tried) >= maxControls {
			return nil, invalid(msgControlTooLarge)
		}
		tried[rev] = true
		blob, err := heads.fetch(ctx, rev, maxControls-len(tried)+1, func(d digest.Digest) bool { return tried[d] })
		switch {
		case errors.Is(err, storage.ErrNotFound), errors.Is(err, storage.ErrCorrupt):
			continue // listed but damaged/unavailable: it carries no authority
		case err != nil:
			return nil, err
		}
		if len(blob) > maxControlBytes-total {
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

// FounderRoles are the roles the founder gets in the default policy.
var FounderRoles = []string{"admin", "member"}

// NewGenesis signs the genesis Control for a workspace founded by founder,
// with the default policy and FounderRoles, and returns its stored bytes and digest, without publishing anything. A caller
// that must record the digest locally can do that first and publish afterwards,
// so a failure to record it never leaves a published control nobody trusts.
func NewGenesis(workspace string, founder Principal, signer signing.Signer) ([]byte, digest.Digest, error) {
	c := Control{Workspace: workspace, Principals: []Principal{founder}, Author: founder.ID, Policy: policy.DefaultSource()}
	for _, role := range FounderRoles {
		c.Bindings = append(c.Bindings, Binding{Device: founder.ID, Role: role})
	}
	blob, err := SignControl(nil, c, signer)
	if err != nil {
		return nil, "", err
	}
	d := digest.FromBytes(blob)
	if _, err := VerifyGenesis(workspace, blob, d); err != nil {
		return nil, "", err
	}
	return blob, d, nil
}

func publishControl(ctx context.Context, store storage.Store, blob []byte) error {
	return store.Publish(ctx, storage.Object{Kind: storage.KindControl, Rev: digest.FromBytes(blob), Head: blob})
}

// PublishGenesis stores a genesis Control from NewGenesis.
func PublishGenesis(ctx context.Context, store storage.Store, blob []byte) error {
	return publishControl(ctx, store, blob)
}

// FindGenesis returns the genesis Control of workspace that author signed, or
// nil when storage shows none. Only the author's key can sign one, so a
// founder whose publish reply was lost recognises its own genesis by it. When
// there are several, the smallest digest wins.
func FindGenesis(ctx context.Context, store storage.Store, workspace string, author signing.DeviceID) (*Verified, error) {
	revs, err := store.Discover(ctx, storage.KindControl, "")
	if err != nil {
		return nil, err
	}
	if len(revs) > maxControls {
		return nil, invalid(msgControlTooLarge)
	}
	revs = append([]digest.Digest(nil), revs...)
	sortDigests(revs)
	for _, rev := range revs {
		blob, err := store.FetchHead(ctx, storage.KindControl, "", rev)
		switch {
		case errors.Is(err, storage.ErrNotFound), errors.Is(err, storage.ErrCorrupt):
			continue
		case err != nil:
			return nil, err
		}
		if len(blob) > maxControlBytes {
			continue
		}
		if v, err := VerifyGenesis(workspace, blob, rev); err == nil && v.Author == author {
			return v, nil
		}
	}
	return nil, nil
}

// CreateControl signs and publishes the genesis Control.
func CreateControl(ctx context.Context, store storage.Store, workspace string, founder Principal, signer signing.Signer) (*Verified, error) {
	blob, d, err := NewGenesis(workspace, founder, signer)
	if err != nil {
		return nil, err
	}
	v, err := VerifyGenesis(workspace, blob, d)
	if err != nil {
		return nil, err
	}
	if err := PublishGenesis(ctx, store, blob); err != nil {
		return nil, err
	}
	return v, nil
}

// UpdateControl signs and publishes the successor of the view's only head.
// mutate edits it. The head's policy must allow the change, signed by signer;
// otherwise the result could never verify, so it is refused with
// ErrNotAllowed before anything is published. A mutation that changes
// nothing publishes nothing and returns the head. Storage has no compare-and-swap, so after publishing it loads the
// DAG again: if another admin published at the same time the result is a
// *ForkError and the caller must not treat the update as settled.
func UpdateControl(ctx context.Context, store storage.Store, view *ControlView, signer signing.Signer, mutate func(*Control) error) (*Verified, error) {
	return updateControl(ctx, store, view, signer, mutate, false)
}

// ErrNotKept is CheckControlKept's answer when the change is not in the head.
var ErrNotKept = errors.New("the control does not hold this change")

// CheckControlKept runs mutate on the head of view and publishes nothing: it
// returns the head when mutate changes nothing there, and ErrNotKept when it
// would. It tells whether a change already published survived a merge.
func CheckControlKept(view *ControlView, signer signing.Signer, mutate func(*Control) error) (*Verified, error) {
	return updateControl(context.Background(), nil, view, signer, mutate, true)
}

func updateControl(ctx context.Context, store storage.Store, view *ControlView, signer signing.Signer, mutate func(*Control) error, check bool) (*Verified, error) {
	head, err := view.Head()
	if err != nil {
		return nil, err
	}
	next := head.Control
	next.Principals = append([]Principal(nil), head.Principals...)
	next.Compactions = cloneCompactions(head.Compactions)
	next.Bindings = slices.Clone(head.Bindings)
	next.Envs = cloneEnvs(head.Envs)
	next.Policy = slices.Clone(head.Policy)
	next.Takeovers = nil // a Control's own, never inherited
	next.Parents = []digest.Digest{head.Digest}
	next.Height = head.Height + 1
	next.Author = signer.Public().DeviceID()
	if _, ok := head.Principal(next.Author); !ok {
		return nil, ErrNotAllowed
	}
	if err := mutate(&next); err != nil {
		return nil, err
	}
	next = next.canonical()
	if err := next.Validate(); err != nil {
		return nil, err
	}
	if len(requiredActions(head.Control, next)) == 0 {
		return head, nil // nothing to change, so nothing to publish
	}
	if check {
		return nil, ErrNotKept
	}
	if err := authorizeChild(head.Control, next); err != nil {
		if errors.Is(err, ErrInvalid) {
			return nil, fmt.Errorf("%w: %w", ErrNotAllowed, err)
		}
		return nil, err
	}
	return publishChild(ctx, store, view, []*Verified{head}, next, signer)
}

// ResolveFork publishes the Control that joins every head of a forked view:
// their 3-way Merge. signer must be allowed to change the policy of every
// head (CanResolve).
func ResolveFork(ctx context.Context, store storage.Store, view *ControlView, signer signing.Signer) (*Verified, error) {
	if !view.Forked() {
		return nil, errors.New("the workspace control is not forked")
	}
	author := signer.Public().DeviceID()
	next := Control{Workspace: view.Workspace, Author: author}
	var maxHeight uint64
	if !view.CanResolve(author) {
		return nil, ErrNotAllowed
	}
	for _, h := range view.Heads {
		next.Parents = append(next.Parents, h.Digest)
		maxHeight = max(maxHeight, h.Height)
	}
	sortDigests(next.Parents)
	next.Height = maxHeight + 1
	merged, err := Merge(view.Heads, view.Get)
	if err != nil {
		return nil, err
	}
	next.Principals, next.Bindings, next.Envs, next.Policy, next.Compactions = merged.Principals, merged.Bindings, merged.Envs, merged.Policy, merged.Compactions
	return publishChild(ctx, store, view, view.Heads, next, signer)
}

// CanResolve reports whether author may join the heads of a forked view.
func (v *ControlView) CanResolve(author signing.DeviceID) bool {
	for _, h := range v.Heads {
		if !mayResolve(h.Control, author) {
			return false
		}
	}
	return true
}

func cloneEnvs(envs []Env) []Env {
	if envs == nil {
		return nil
	}
	out := make([]Env, len(envs))
	for i, e := range envs {
		out[i] = Env{Resource: e.Resource, Labels: slices.Clone(e.Labels)}
	}
	return out
}

func publishChild(ctx context.Context, store storage.Store, view *ControlView, parents []*Verified, next Control, signer signing.Signer) (*Verified, error) {
	base := parents[0]
	for _, p := range parents {
		if p.Digest < base.Digest {
			base = p
		}
	}
	blob, err := SignControl(&base.Control, next, signer)
	if err != nil {
		return nil, err
	}
	v, err := VerifyChild(parents, blob, view.Get)
	if err != nil {
		return nil, err
	}
	if err := publishControl(ctx, store, blob); err != nil {
		return nil, err
	}
	after, err := LoadControl(ctx, store, view.Workspace, view.Genesis, []digest.Digest{v.Digest})
	if err != nil {
		return nil, err
	}
	if after.Forked() {
		return nil, &ForkError{Heads: after.Heads}
	}
	return v, nil
}

// SameMembersSince reports whether the view has one head and every Control
// from from (excluded) to that head lists the members from lists: they changed
// only the compactions. A removal undone by a later approval does not count as
// unchanged.
func (v *ControlView) SameMembersSince(from digest.Digest) bool {
	start, ok := v.Get(from)
	if !ok || v.Forked() {
		return false
	}
	seen := map[digest.Digest]bool{from: true}
	queue := []*Verified{v.Heads[0]}
	for len(queue) > 0 {
		c := queue[0]
		queue = queue[1:]
		if seen[c.Digest] {
			continue
		}
		seen[c.Digest] = true
		if !c.SameMembers(start.Control) || len(c.Parents) == 0 {
			return false
		}
		for _, p := range c.Parents {
			parent, ok := v.Get(p)
			if !ok {
				return false
			}
			queue = append(queue, parent)
		}
	}
	return true
}

// Since returns from and every Control of head's history that from does not
// precede: the Controls in force at some point after from, up to head. A
// Control on a fork branch from never saw counts too. It returns nil when the
// view lacks from, head or a Control between them.
func (v *ControlView) Since(from, head digest.Digest) []*Verified {
	start, ok := v.Get(from)
	if !ok {
		return nil
	}
	older := map[digest.Digest]bool{}
	queue := []digest.Digest{from}
	for len(queue) > 0 {
		d := queue[0]
		queue = queue[1:]
		if older[d] {
			continue
		}
		c, ok := v.Get(d)
		if !ok {
			return nil
		}
		older[d] = true
		queue = append(queue, c.Parents...)
	}
	out := []*Verified{start}
	seen := map[digest.Digest]bool{}
	queue = []digest.Digest{head}
	for len(queue) > 0 {
		d := queue[0]
		queue = queue[1:]
		if seen[d] || older[d] {
			continue
		}
		seen[d] = true
		c, ok := v.Get(d)
		if !ok {
			return nil
		}
		out = append(out, c)
		queue = append(queue, c.Parents...)
	}
	return out
}

// MembershipUnbroken checks that id was never removed between from and head.
// Absence before a device first joins is not removal. This also lets a device
// judge whether its own accepted-state checkpoint predates a revocation.
// Fork branches are checked until they meet the ancestors of from.
type membershipQuery struct {
	head, from digest.Digest
	id         signing.DeviceID
}

func (v *ControlView) MembershipUnbroken(head, from digest.Digest, id signing.DeviceID) bool {
	key := membershipQuery{head: head, from: from, id: id}
	if cached, ok := v.membership.Load(key); ok {
		if unbroken, ok := cached.(bool); ok {
			return unbroken
		}
	}
	result := v.membershipUnbroken(head, from, id)
	v.membership.Store(key, result)
	return result
}

// Signed states commonly share a Control epoch. Memoizing its decision avoids
// re-walking the same immutable history for every candidate revision.
func (v *ControlView) membershipUnbroken(head, from digest.Digest, id signing.DeviceID) bool {
	older := map[digest.Digest]bool{}
	queue := []digest.Digest{from}
	for len(queue) > 0 {
		d := queue[0]
		queue = queue[1:]
		if older[d] {
			continue
		}
		c, ok := v.Get(d)
		if !ok {
			return false
		}
		older[d] = true
		queue = append(queue, c.Parents...)
	}
	seen := map[digest.Digest]bool{}
	reached := false
	queue = []digest.Digest{head}
	for len(queue) > 0 {
		d := queue[0]
		queue = queue[1:]
		if d == from {
			reached = true
		}
		if seen[d] || older[d] {
			continue
		}
		seen[d] = true
		c, ok := v.Get(d)
		if !ok {
			return false
		}
		if _, present := c.Principal(id); !present {
			for _, p := range c.Parents {
				parent, ok := v.Get(p)
				if !ok {
					return false
				}
				if _, wasPresent := parent.Principal(id); wasPresent {
					return false
				}
			}
		}
		queue = append(queue, c.Parents...)
	}
	return reached
}

const msgControlTooLarge = "control DAG is too large"
