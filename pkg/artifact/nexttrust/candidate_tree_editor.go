package nexttrust

import (
	"bytes"
	"context"
	"crypto/hpke"
	"crypto/rand"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

type candidateTreeAuthorChild struct {
	slot uint64
	id   nextwire.ObjectID
	pub  hpke.PublicKey
}

// Exactly one of add/remove means insert/delete a person. Both mean
// replace an exact existing person leaf at its stable slot with a fresh
// seed and device wraps; never an insertion or capacity growth.
type candidateTreePathEdit struct {
	slot     uint64
	add      *candidateTreeAuthorChild
	leafWire []byte
	remove   nextwire.ObjectID
}
type candidateTreePathPlan struct {
	root       nextwire.ObjectID
	depth      uint64
	introduced [][]byte
	retained   []nextwire.ObjectID
	reads      int
	secret     []byte
}

func (p *candidateTreePathPlan) close() {
	if p != nil {
		clear(p.secret)
		p.secret = nil
	}
}

type candidateTreePathEditor struct {
	reader     candidateObjectReader
	trust      *candidateInitialTrust
	budget     CandidateFixtureBudget
	generation uint64
	edit       *candidateTreePathEdit
	plan       *candidateTreePathPlan
	retained   map[nextwire.ObjectID]bool
}

// candidateEditAuthenticatedTree edits the exact selected path of the
// signed current tree only. The caller must separately verify membership
// authorization, seat/roster changes and retained-root ownership. This
// does not write, publish, mutate pins or prepare a complete Anchor.
func candidateEditAuthenticatedTree(ctx context.Context, reader candidateObjectReader, s *candidateAuthenticatedScope, edit *candidateTreePathEdit, b CandidateFixtureBudget) (*candidateTreePathPlan, error) {
	if s == nil || edit == nil || s.root == nil || s.trust.device != s.trust.grant.body.Authority || (edit.add == nil && edit.remove == (nextwire.ObjectID{})) {
		return nil, artifact.ErrInvalid
	}
	if s.root.Generation == ^uint64(0) {
		return nil, ErrHandoverUnsupported
	}
	targetDepth := uint64(1)
	for rest := edit.slot >> 2; rest != 0; rest >>= 2 {
		targetDepth++
	}
	depth := max(targetDepth, s.root.Level)
	if depth > 32 || depth > b.MaxTreeDepth {
		return nil, nextwire.ErrPayloadBudget
	}
	if edit.add != nil {
		if err := candidateCheckEditedLeaf(s.trust, edit, b); err != nil {
			return nil, err
		}
	}
	if targetDepth > s.root.Level && (edit.add == nil || edit.remove != (nextwire.ObjectID{})) {
		return nil, ErrReference
	}
	p := &candidateTreePathPlan{depth: depth}
	e := &candidateTreePathEditor{reader: reader, trust: s.trust, budget: b, generation: s.root.Generation + 1, edit: edit, plan: p, retained: make(map[nextwire.ObjectID]bool)}
	if edit.add != nil {
		p.introduced = append(p.introduced, edit.leafWire)
	}
	old := &candidateTreeNode{Generation: s.root.Generation, Level: s.root.Level, Index: 0, Seals: s.root.Seals}
	var children []candidateTreeAuthorChild
	var err error
	if depth == old.Level {
		children, err = e.editChildren(ctx, old)
	} else {
		children, err = e.growRoot(ctx, old, depth)
	}
	if err != nil {
		return nil, err
	}
	if len(children) == 0 {
		return nil, artifact.ErrAuthority
	}
	if err = e.sealRoot(ctx, children); err != nil {
		p.close()
		return nil, err
	}
	for id := range e.retained {
		p.retained = append(p.retained, id)
	}
	slices.SortFunc(p.retained, func(a, c nextwire.ObjectID) int { return slices.Compare(a[:], c[:]) })
	return p, nil
}
func (e *candidateTreePathEditor) sealRoot(ctx context.Context, children []candidateTreeAuthorChild) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	seed := make([]byte, 32)
	if _, err := rand.Read(seed); err != nil {
		return err
	}
	keep := false
	defer func() {
		if !keep {
			clear(seed)
		}
	}()
	seals, err := e.seals(children, e.plan.depth, 0, seed)
	if err != nil {
		return err
	}
	plain, err := artifact.EncodeBounded(&candidateRootTree{Generation: e.generation, Level: e.plan.depth, Seals: seals, MadeBy: e.trust.device}, e.budget.Payload.MaxBytes)
	if err != nil {
		return err
	}
	a := e.trust.anchor
	wire, id, err := nextwire.EncodePack(a.body.Workspace, a.body.Scope, nextwire.TreeRoot, plain, e.budget.MaxPackBytes)
	if err != nil {
		return err
	}
	e.plan.root = id
	e.plan.introduced = append(e.plan.introduced, wire)
	e.plan.secret = seed
	keep = true
	return nil
}
func (e *candidateTreePathEditor) sealNode(ctx context.Context, children []candidateTreeAuthorChild, level, index uint64) (*candidateTreeAuthorChild, error) {
	if len(children) == 0 {
		return nil, artifact.ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	seed := make([]byte, 32)
	if _, err := rand.Read(seed); err != nil {
		return nil, err
	}
	defer clear(seed)
	priv, err := hpke.MLKEM768X25519().DeriveKeyPair(seed)
	if err != nil {
		return nil, err
	}
	pub := priv.PublicKey()
	seals, err := e.seals(children, level, index, seed)
	if err != nil {
		return nil, err
	}
	plain, err := artifact.EncodeBounded(&candidateTreeNode{Generation: e.generation, Level: level, Index: index, Public: pub.Bytes(), Seals: seals, MadeBy: e.trust.device}, e.budget.Payload.MaxBytes)
	if err != nil {
		return nil, err
	}
	a := e.trust.anchor
	wire, id, err := nextwire.EncodePack(a.body.Workspace, a.body.Scope, nextwire.TreeNode, plain, e.budget.MaxPackBytes)
	if err != nil {
		return nil, err
	}
	e.plan.introduced = append(e.plan.introduced, wire)
	return &candidateTreeAuthorChild{slot: index & 3, id: id, pub: pub}, nil
}
func (e *candidateTreePathEditor) seals(children []candidateTreeAuthorChild, level, index uint64, seed []byte) ([]candidateChildSeal, error) {
	if len(children) == 0 || len(children) > 4 {
		return nil, artifact.ErrInvalid
	}
	slices.SortFunc(children, func(a, c candidateTreeAuthorChild) int {
		if a.slot < c.slot {
			return -1
		}
		if a.slot > c.slot {
			return 1
		}
		return 0
	})
	a := e.trust.anchor
	seals := make([]candidateChildSeal, 0, len(children))
	for _, c := range children {
		info := candidateHPKEInfo(a.body.Workspace, a.body.Scope, e.generation, level, index, c.slot)
		enc, sender, err := hpke.NewSender(c.pub, hpke.HKDFSHA384(), hpke.AES256GCM(), info)
		if err != nil {
			return nil, err
		}
		ct, err := sender.Seal(nil, seed)
		if err != nil {
			return nil, err
		}
		seals = append(seals, candidateChildSeal{Slot: c.slot, Child: c.id, Enc: enc, CT: ct})
	}
	if err := candidateSealShape(seals); err != nil {
		return nil, err
	}
	return seals, nil
}

func candidateCheckEditedLeaf(t *candidateInitialTrust, edit *candidateTreePathEdit, b CandidateFixtureBudget) error {
	if len(edit.leafWire) == 0 || edit.add.pub == nil || edit.add.slot != edit.slot&3 {
		return artifact.ErrInvalid
	}
	p, id, err := nextwire.DecodePack(edit.leafWire, b.MaxPackBytes)
	if err != nil {
		return err
	}
	a := t.anchor
	if id != edit.add.id || p.Content != nextwire.TreeLeaf || p.Workspace != a.body.Workspace || p.Scope != a.body.Scope {
		return ErrReference
	}
	var leaf candidateTreeLeaf
	if err = artifact.DecodeBounded(p.Payload, &leaf, b.Payload.MaxBytes); err != nil {
		return err
	}
	if leaf.Index != edit.slot || leaf.MadeBy != t.grant.body.Authority || !bytes.Equal(leaf.Public, edit.add.pub.Bytes()) || len(leaf.Wraps) == 0 {
		return ErrLink
	}
	seen := make(map[nextwire.DeviceID]bool, len(leaf.Wraps))
	for _, w := range leaf.Wraps {
		if seen[w.Device] || len(w.Wrap) == 0 {
			return artifact.ErrInvalid
		}
		seen[w.Device] = true
	}
	return nil
}
