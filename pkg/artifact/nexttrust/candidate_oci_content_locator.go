package nexttrust

import (
	"context"
	"encoding/hex"
	"math"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
)

// ReadCandidateContentWithoutOwnership demonstrates only the proposed
// direct SHA-256 transport lookup on the existing explicit fixture transport.
// It intentionally does NOT establish an owning root, its availability,
// signed authorization or retention. The caller must separately prove
// those protocol facts. This method is not used by the existing reader.
func (r *CandidateFixtureOCIReader) ReadCandidateContentWithoutOwnership(ctx context.Context, placement CandidateFixturePlacement, ref *nextwire.CandidateContentLocator, maxBytes int) ([]byte, error) {
	if r == nil || r.transport == nil || ref == nil || ref.Size == 0 || (placement != CandidateFixtureControl && placement != CandidateFixtureData) {
		return nil, artifact.ErrInvalid
	}
	if maxBytes < 0 || ref.Size > math.MaxInt64 || ref.Size > uint64(maxBytes) {
		return nil, nextwire.ErrPayloadBudget
	}
	d := &ocispec.Descriptor{MediaType: "application/octet-stream", Digest: digest.NewDigestFromEncoded(digest.SHA256, hex.EncodeToString(ref.Object[:])), Size: int64(ref.Size)}
	raw, err := r.transport.ReadBlob(ctx, placement, d, maxBytes)
	if err != nil {
		return nil, err
	}
	if err = nextwire.VerifyCandidateContentLocator(ref, raw, maxBytes); err != nil {
		return nil, ErrReference
	}
	return raw, nil
}
