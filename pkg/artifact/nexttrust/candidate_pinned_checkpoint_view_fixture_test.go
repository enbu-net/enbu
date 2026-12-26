package nexttrust

import (
	"maps"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// The separate read witness deliberately requires a previously verified
// known own-device membership baseline. Synthetic missing/revoked
// baseline states must not be treated as an empty valid baseline.
func CandidateCheckPinnedWitnessUnknownBaselineForTest(prior *CandidateScaleAuthorityReceipt) error {
	if !prior.valid() {
		return artifact.ErrInvalid
	}
	p := *prior.proof
	p.inventory = nil
	if out, err := NewCandidatePinnedCheckpointWitness(&CandidateScaleAuthorityReceipt{proof: &p}); out != nil || err == nil {
		return artifact.ErrInvalid
	}
	p = *prior.proof
	p.retired = maps.Clone(p.retired)
	if p.retired == nil {
		p.retired = make(map[nextwire.DeviceID]bool)
	}
	p.retired[p.value.Device] = true
	if out, err := NewCandidatePinnedCheckpointWitness(&CandidateScaleAuthorityReceipt{proof: &p}); out != nil || err == nil {
		return artifact.ErrInvalid
	}
	return nil
}
