package nexttrust

import (
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// GrantProof proves historical signature validity under an exactly
// referenced threshold-checked Root and the supplied Grant succession.
// It does not establish that this Grant is currently active/carried.
type GrantProof struct {
	ref          nextwire.RecordRef
	root         *RootProof
	body         *nextwire.Grant
	previous     *GrantProof
	recoveryOnly bool
}

func (g *GrantProof) valid() bool { return g != nil && g.root.valid() && g.body != nil }

func (g *GrantProof) Ref() nextwire.RecordRef { return g.ref }
func (g *GrantProof) Term() uint64            { return g.body.Term }
func (g *GrantProof) RecoveryOnly() bool      { return g.recoveryOnly }

// CheckGrant checks the historical signing Root and exact earlier Grant
// link. A valid proof may still be historical/inactive or require review.
func CheckGrant(root *RootProof, previous *GrantProof, expected nextwire.RecordRef, wire []byte, limit int) (*GrantProof, error) {
	if !root.valid() || previous != nil && !previous.valid() {
		return nil, artifact.ErrInvalid
	}
	envelope, err := checkedEnvelope(nextwire.GrantStatement, expected, wire, limit)
	if err != nil {
		return nil, err
	}
	g, _, err := nextwire.DecodeGrantBody(envelope.Body, limit)
	if err != nil {
		return nil, err
	}
	if g.Root != root.ref {
		return nil, ErrReference
	}
	if g.Workspace != root.workspace {
		return nil, ErrLink
	}
	if (g.Previous == nil) != (previous == nil) {
		return nil, ErrReference
	}
	if previous != nil {
		if *g.Previous != previous.ref {
			return nil, ErrReference
		}
		if g.Workspace != previous.body.Workspace || g.Scope != previous.body.Scope || g.Term <= previous.body.Term {
			return nil, ErrLink
		}
	}
	count, err := countSignatures(envelope, nil, root.signers)
	if err != nil {
		return nil, err
	}
	if count.next < root.threshold {
		return nil, ErrThreshold
	}
	return &GrantProof{ref: expected, root: root, body: g, previous: previous, recoveryOnly: !count.nextDevice}, nil
}

func GrantSiblingFork(a, b *GrantProof) bool {
	return a.valid() && b.valid() && a.body.Workspace == b.body.Workspace && a.body.Scope == b.body.Scope &&
		a.body.Term == b.body.Term && a.ref.Statement != b.ref.Statement
}

// GrantRootOnChain identifies historical Root-chain membership only. It
// never declares a Grant active: current carry/newest-term/fork rules and
// review belong to a later checked pin state.
func GrantRootOnChain(g *GrantProof, current *RootProof) bool {
	if !g.valid() || !current.valid() || g.root.workspace != current.workspace {
		return false
	}
	for r := current; r != nil; r = r.previous {
		if r.ref.Statement == g.root.ref.Statement {
			return true
		}
	}
	return false
}

// GrantPathReviewRequired classifies all strictly later Grants on one
// supplied verified succession. Root review remains sticky; no review is
// recorded by calling this function.
func GrantPathReviewRequired(from, to *GrantProof) (bool, error) {
	if !from.valid() || !to.valid() || from.body.Workspace != to.body.Workspace || from.body.Scope != to.body.Scope {
		return false, ErrLink
	}
	review := false
	for g := to; g != nil; g = g.previous {
		if g.ref.Statement == from.ref.Statement {
			return review, nil
		}
		review = review || g.recoveryOnly || g.root.reviewOnPath
	}
	return false, ErrLink
}
