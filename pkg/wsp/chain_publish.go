package wsp

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/enbu-net/enbu/pkg/policy"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/opencontainers/go-digest"
)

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
// founder whose publish reply was lost recognizes its own genesis by it. When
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
	return nil, nil //nolint:nilnil // documented above: nil when storage shows none.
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
	next.Principals, next.Bindings, next.Envs, next.Policy, next.Compactions, next.Storage = merged.Principals, merged.Bindings, merged.Envs, merged.Policy, merged.Compactions, merged.Storage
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
