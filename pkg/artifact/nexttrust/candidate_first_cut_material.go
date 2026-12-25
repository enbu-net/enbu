package nexttrust

import (
	"context"
	"crypto/sha512"
	"hash"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func candidateAuthorCutChunks(ctx context.Context, reader candidateObjectReader, scope *candidateAuthenticatedScope, core *replayCoreResult, loc *CandidateFixtureLocator, b CandidateFirstCutBudget) ([][]byte, error) {
	return candidateAuthorValueChunks(ctx, reader, scope.trust.anchor, core.live[0].Value, loc, b)
}
func candidateAuthorValueChunks(ctx context.Context, reader candidateObjectReader, anchor *AnchorProof, value *nextwire.ArtifactValue, loc *CandidateFixtureLocator, b CandidateFirstCutBudget) ([][]byte, error) {
	blob := value.Material.Blob
	if blob == nil {
		if len(value.Material.Inline) > b.MaxMaterialBytes {
			return nil, nextwire.ErrPayloadBudget
		}
		return nil, nil
	}
	if blob.Size == 0 || uint64(len(blob.Chunks)) != 1+(blob.Size-1)/nextwire.MaterialChunkBytes {
		return nil, artifact.ErrInvalid
	}
	if b.MaxMaterialBytes < 0 || blob.Size > uint64(b.MaxMaterialBytes) || len(blob.Chunks) > b.MaxChunks {
		return nil, nextwire.ErrPayloadBudget
	}
	h := sha512.New384()
	out := make([][]byte, 0, len(blob.Chunks))
	remaining := b.MaxPlanBytes
	seen := make(map[nextwire.ObjectID]bool, len(blob.Chunks))
	for i, id := range blob.Chunks {
		expected := nextwire.MaterialChunkBytes
		if i == len(blob.Chunks)-1 {
			expected = blob.Size - uint64(i)*nextwire.MaterialChunkBytes
		}
		if expected == 0 || expected > nextwire.MaterialChunkBytes {
			return nil, artifact.ErrInvalid
		}
		wire, err := candidateAuthorCheckedChunk(ctx, reader, anchor, loc, id, blob.DEK, int(expected), b.Fixture.MaxPackBytes, h)
		if err != nil {
			return nil, err
		}
		// A repeated digest is legitimate in material order. Hash every
		// occurrence, but the independently owning root holds each
		// immutable ciphertext object once.
		if !seen[id] {
			if len(wire) > remaining {
				return nil, nextwire.ErrPayloadBudget
			}
			remaining -= len(wire)
			out = append(out, wire)
			seen[id] = true
		}
	}
	if artifact.Digest(h.Sum(nil)) != blob.SHA384 {
		return nil, ErrCandidateMaterialDigest
	}
	return out, nil
}

func candidateAuthorCheckedChunk(ctx context.Context, reader candidateObjectReader, a *AnchorProof, loc *CandidateFixtureLocator, id nextwire.ObjectID, dek []byte, expected, maxPackBytes int, h hash.Hash) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	limit := min(maxPackBytes, expected+512)
	wire, err := reader.Get(ctx, loc, id, limit)
	if err != nil {
		return nil, err
	}
	pack, err := checkExactPack(a, id, nextwire.Material, wire, limit)
	if err != nil {
		return nil, err
	}
	plain, err := candidateOpenPack(pack, dek, expected)
	if err != nil {
		return nil, err
	}
	defer clear(plain)
	if len(plain) != expected {
		return nil, ErrReference
	}
	if _, err = h.Write(plain); err != nil {
		return nil, err
	}
	return wire, nil
}
