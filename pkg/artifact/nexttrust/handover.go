package nexttrust

import "errors"

var ErrHandoverUnsupported = errors.New("next trust handover needs a cross-term or emergency proof")

type HandoverRelation uint8

const (
	HandoverUnknown HandoverRelation = iota
	NormalHandoverLink
	HandoverReviewRequired
	HandoverForkAtPin
)

// CheckNormalHandover verifies the narrow case where a newer Grant's
// exact base is in the pinned Anchor's term. The first Anchor may use a
// later descendant of the base, but that previous link is also exact.
// Both paths are greedy, checked same-term paths. An earlier base needs
// review; a base in another term or emergency membership needs a separate
// proof. This is only the handover link/review classification: no current
// Grant activation, membership, revocation, keys or pin are approved.
func CheckNormalHandover(pin, first *AnchorProof, basePath, previousPath []*AnchorProof) (HandoverRelation, error) {
	if !pin.valid() || !first.valid() || first.body.Seq != 0 ||
		first.grant.body.Term <= pin.grant.body.Term || first.body.Workspace != pin.body.Workspace ||
		first.body.Scope != pin.body.Scope {
		return HandoverUnknown, ErrLink
	}
	if first.grant.body.Base == nil {
		return HandoverUnknown, ErrHandoverUnsupported
	}
	if len(basePath) == 0 || len(previousPath) == 0 || !basePath[0].valid() || !previousPath[0].valid() {
		return HandoverUnknown, ErrLink
	}
	base := basePath[0]
	if base.ref != *first.grant.body.Base || first.body.Previous == nil || previousPath[0].ref != *first.body.Previous {
		return HandoverUnknown, ErrReference
	}
	if !sameTerm(pin, base) {
		return HandoverUnknown, ErrHandoverUnsupported
	}
	previous, err := CheckSameTermPath(base, previousPath)
	if err != nil {
		return HandoverUnknown, err
	}
	if previous != SameStatement && previous != DescendsFromPin {
		return HandoverUnknown, ErrLink
	}
	review, err := GrantPathReviewRequired(pin.grant, first.grant)
	if err != nil {
		return HandoverUnknown, ErrHandoverUnsupported
	}
	return classifyHandoverBase(pin, basePath, review)
}

func classifyHandoverBase(pin *AnchorProof, basePath []*AnchorProof, review bool) (HandoverRelation, error) {
	if basePath[0].body.Seq < pin.body.Seq {
		if len(basePath) != 1 {
			return HandoverUnknown, ErrLink
		}
		return HandoverReviewRequired, nil
	}
	relation, err := CheckSameTermPath(pin, basePath)
	if err != nil {
		return HandoverUnknown, err
	}
	if relation == ForkAtPin {
		return HandoverForkAtPin, nil
	}
	if review {
		return HandoverReviewRequired, nil
	}
	return NormalHandoverLink, nil
}
