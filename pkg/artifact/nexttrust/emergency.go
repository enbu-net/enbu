package nexttrust

import (
	"errors"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

var ErrMembershipCommitment = errors.New("next trust emergency roster commitment does not match the Grant")

// EmergencyMembershipProof binds supplied plaintext roster pages to the
// exact signed emergency Grant of a checked first Anchor. It proves
// neither index completeness nor authenticated decryption, key access,
// current activation or a new durable pin. A zero value is not a proof.
type EmergencyMembershipProof struct {
	first  *AnchorProof
	review bool
}

func (p *EmergencyMembershipProof) ReviewRequired() bool {
	return p == nil || !p.first.valid() || p.review
}

// CheckEmergencyMembership checks the first Anchor's emergency membership
// commitment. An optional earlier pin must be in the same workspace/scope
// and on the supplied Grant succession at a smaller term. Review is only
// classified and remains unresolved; an emergency membership approved
// by the Root is not itself approval of a Recovery-only transition.
func CheckEmergencyMembership(pin, first *AnchorProof, pages [][]byte, maxPageBytes, maxTotalBytes int) (*EmergencyMembershipProof, error) {
	if !first.valid() || first.body.Seq != 0 || first.body.Previous != nil ||
		first.grant.body.Base != nil || first.grant.body.Membership == nil || pin != nil && !pin.valid() {
		return nil, artifact.ErrInvalid
	}
	review := grantNeedsReview(first.grant)
	if pin != nil {
		if first.grant.body.Term <= pin.grant.body.Term || first.body.Scope != pin.body.Scope || first.body.Workspace != pin.body.Workspace {
			return nil, ErrLink
		}
		crossingReview, err := GrantPathReviewRequired(pin.grant, first.grant)
		if err != nil {
			return nil, err
		}
		review = review || crossingReview
	}
	digest, err := nextwire.RosterCommitment(pages, maxPageBytes, maxTotalBytes)
	if err != nil {
		return nil, err
	}
	if digest != *first.grant.body.Membership {
		return nil, ErrMembershipCommitment
	}
	return &EmergencyMembershipProof{first: first, review: review}, nil
}
