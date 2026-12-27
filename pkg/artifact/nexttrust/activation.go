package nexttrust

import (
	"errors"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

var ErrCarry = errors.New("next trust proof has invalid or incomplete Grant carry")

// CarryProof checks the exact carried references at every Root in a
// complete verified ancestry. It is not a checked recovery transition or
// an assertion that the supplied Roots are the newest observed versions.
type CarryProof struct {
	root   *RootProof
	grants map[nextwire.ScopeID]*GrantProof
	roots  map[nextwire.StatementID]bool
}

func (c *CarryProof) valid() bool {
	return c != nil && c.root.valid() && c.grants != nil && c.roots != nil
}

// CheckCarry verifies the complete current Root carry list against the
// predecessor's checked carry list. Each referenced object is mandatory;
// duplicate scopes are invalid. A Grant omitted by a Root cannot be
// reintroduced as a carry at a subsequent Root. A newly signed Grant may
// instead be carried from the immediate predecessor's Root.
func CheckCarry(previous *CarryProof, root *RootProof, carried []*GrantProof) (*CarryProof, error) {
	if !root.valid() || (root.previous == nil) != (previous == nil) ||
		previous != nil && (!previous.valid() || previous.root.ref != root.previous.ref) {
		return nil, artifact.ErrInvalid
	}
	if len(carried) != len(root.grants) {
		return nil, ErrCarry
	}
	byRef := make(map[nextwire.RecordRef]*GrantProof, len(carried))
	for _, g := range carried {
		if !g.valid() || byRef[g.ref] != nil {
			return nil, ErrCarry
		}
		byRef[g.ref] = g
	}
	roots := make(map[nextwire.StatementID]bool)
	for r := root; r != nil; r = r.previous {
		roots[r.ref.Statement] = true
	}
	byScope := make(map[nextwire.ScopeID]*GrantProof, len(carried))
	for _, ref := range root.grants {
		g := byRef[ref]
		if g == nil || byScope[g.body.Scope] != nil || !continuesCarry(previous, g) || !grantPathOnRoots(g, roots) {
			return nil, ErrCarry
		}
		byScope[g.body.Scope] = g
	}
	return &CarryProof{root: root, grants: byScope, roots: roots}, nil
}

func continuesCarry(previous *CarryProof, g *GrantProof) bool {
	if previous == nil || g.body.Workspace != previous.root.workspace {
		return false
	}
	// Another signature set over the same body is the same Grant.
	prior := previous.grants[g.body.Scope]
	if prior != nil && prior.ref.Statement == g.ref.Statement {
		return true
	}
	if g.root.ref.Statement != previous.root.ref.Statement {
		return false
	}
	// The prior Root may have signed a newer Grant before its successor
	// carried it; do not treat a merely signed, stale or conflicting term
	// as a continuation of a known carry for this scope.
	if prior == nil {
		return true
	}
	if g.body.Term <= prior.body.Term {
		return false
	}
	for p := g.previous; p != nil; p = p.previous {
		if p.ref.Statement == prior.ref.Statement {
			return true
		}
	}
	return false
}

type ActivationState uint8

const (
	InactiveGrant ActivationState = iota
	HistoricalGrant
	EligibleGrant
	GrantReviewRequired
	GrantForkObserved
)

// ActivationProof classifies a candidate against explicit supplied
// observations for its scope and a verified carry chain. EligibleGrant
// is only a necessary check; missing observations, actual pin selection,
// recovery progression and roster authorization remain independent.
type ActivationProof struct {
	state ActivationState
}

func (a ActivationProof) State() ActivationState { return a.state }

// CheckActivation returns the status with respect to the provided Root
// and observations, not any undiscovered network records. A newer eligible
// Grant supersedes an older candidate; an actually observed same-term
// verified fork at that candidate's position is reported separately.
func CheckActivation(carry *CarryProof, candidate *GrantProof, observed []*GrantProof) (ActivationProof, error) {
	if !carry.valid() || !candidate.valid() {
		return ActivationProof{}, artifact.ErrInvalid
	}
	if !grantPathOnRoots(candidate, carry.roots) {
		return ActivationProof{}, nil
	}
	if !eligibleGrant(carry, candidate) {
		return ActivationProof{state: HistoricalGrant}, nil
	}
	if g := carry.grants[candidate.body.Scope]; g != nil {
		observed = append(append([]*GrantProof(nil), observed...), g)
	}
	state := EligibleGrant
	forkObserved := false
	if carry.root.reviewOnPath || grantNeedsReview(candidate) {
		state = GrantReviewRequired
	}
	for _, g := range observed {
		if !g.valid() || g.body.Scope != candidate.body.Scope || g.body.Workspace != candidate.body.Workspace {
			return ActivationProof{}, ErrLink
		}
		if !grantPathOnRoots(g, carry.roots) {
			continue
		}
		if GrantSiblingFork(g, candidate) {
			forkObserved = true
		}
		if eligibleGrant(carry, g) && g.body.Term > candidate.body.Term {
			state = HistoricalGrant
		}
	}
	if forkObserved && state != HistoricalGrant {
		state = GrantForkObserved
	}
	return ActivationProof{state: state}, nil
}

func eligibleGrant(carry *CarryProof, g *GrantProof) bool {
	if g.root.ref.Statement == carry.root.ref.Statement {
		return true
	}
	carried := carry.grants[g.body.Scope]
	return carried != nil && carried.ref.Statement == g.ref.Statement
}

// These checks run when classifying an observed Grant/Root transition,
// not for every ordinary Anchor or data-plane operation. The Root index
// belongs to a fully checked ancestry and is rebuilt only at Root changes.
func grantPathOnRoots(g *GrantProof, roots map[nextwire.StatementID]bool) bool {
	for p := g; p != nil; p = p.previous {
		if !roots[p.root.ref.Statement] {
			return false
		}
	}
	return true
}

func grantNeedsReview(g *GrantProof) bool {
	for p := g; p != nil; p = p.previous {
		if p.recoveryOnly || p.root.reviewOnPath {
			return true
		}
	}
	return false
}
