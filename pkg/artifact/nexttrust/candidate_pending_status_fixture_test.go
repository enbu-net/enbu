package nexttrust

import (
	"crypto/sha512"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// Remove a required signed history-index object, then re-encode the local
// checksum. Synthetic fixture demonstrates that a checksum alone is not
// an authenticated staged proof.
func CandidatePendingWithoutHistoryForTest(p *CandidateIssuance) (*CandidateIssuance, error) {
	if p == nil || p.body.Version != 4 {
		return nil, artifact.ErrInvalid
	}
	body := p.body
	body.Roots = slices.Clone(body.Roots)
	objects := slices.Clone(body.Roots[1].Objects)
	found := -1
	for i, raw := range objects {
		pack, _, err := nextwire.DecodePack(raw, MaxCandidateIssuanceBytes)
		if err == nil && pack.Content == nextwire.HistoryIndex {
			found = i
			break
		}
	}
	if found < 0 {
		return nil, artifact.ErrInvalid
	}
	body.Roots[1].Objects = slices.Delete(objects, found, found+1)
	raw, err := artifact.EncodeBounded(&candidateDeviceIssuanceBody{Body: body, Selection: p.selection}, MaxCandidateIssuanceBytes-sha512.Size384)
	if err != nil {
		return nil, err
	}
	sum := sha512.Sum384(raw)
	return DecodeCandidateIssuance(append(sum[:], raw...), MaxCandidateIssuanceBytes)
}
