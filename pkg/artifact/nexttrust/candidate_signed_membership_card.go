package nexttrust

import (
	"bytes"
	"context"

	"github.com/enbu-net/enbu/pkg/artifact"
)

// CandidateInitialAuthorityPublic is the actual immutable initial
// candidate authority card and initial exact pin identity. It is not a
// current active authority observation or issuance proof.
type CandidateInitialAuthorityPublic struct {
	Card []byte
	Pin  CandidatePinValue
}

// ReadCandidateInitialAuthorityPublic verifies the actual exact signed
// genesis Root, Grant and initial Anchor under the candidate profile.
// Administrative records are retained; no old Snapshot or Coverage
// data is required. It reads public card bytes only.
func ReadCandidateInitialAuthorityPublic(ctx context.Context, source *CandidateFixtureOCIReader, initial *CandidateFixtureInput, b CandidateFixtureBudget) (*CandidateInitialAuthorityPublic, error) {
	if source == nil || initial == nil {
		return nil, artifact.ErrInvalid
	}
	reader, err := source.candidateOperation()
	if err != nil {
		return nil, err
	}
	trust, err := checkCandidatePublicInitialTrust(ctx, reader, initial, b)
	if err != nil {
		return nil, err
	}
	if trust.grant.body.Term != 1 || trust.grant.body.Authority != initial.Device {
		return nil, artifact.ErrAuthority
	}
	value := CandidatePinValue{Workspace: trust.anchor.body.Workspace, Scope: trust.anchor.body.Scope, Device: initial.Device, Root: trust.grant.root.ref, Grant: trust.grant.ref, Anchor: trust.anchor.ref, Term: 1, Sequence: 0}
	if !value.valid() {
		return nil, artifact.ErrInvalid
	}
	return &CandidateInitialAuthorityPublic{Card: bytes.Clone(trust.cardWire), Pin: value}, nil
}
