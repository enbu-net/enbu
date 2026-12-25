package nexttrust

import (
	"context"
	"crypto/sha512"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

type candidateChunkRange struct {
	first, last, offset, length, fetchedBytes uint64
}

func candidateChunkSpan(req *CandidateFixtureMaterialRequest, blob *nextwire.BlobMaterial) (candidateChunkRange, error) {
	offset, length, err := candidateMaterialRange(req, blob.Size)
	if err != nil {
		return candidateChunkRange{}, err
	}
	if blob.Size == 0 || length == 0 || uint64(len(blob.Chunks)) != 1+(blob.Size-1)/nextwire.MaterialChunkBytes {
		return candidateChunkRange{}, artifact.ErrInvalid
	}
	first, last := offset/nextwire.MaterialChunkBytes, (offset+length-1)/nextwire.MaterialChunkBytes
	end := blob.Size
	if last+1 < uint64(len(blob.Chunks)) {
		end = (last + 1) * nextwire.MaterialChunkBytes
	}
	return candidateChunkRange{first: first, last: last, offset: offset, length: length, fetchedBytes: end - first*nextwire.MaterialChunkBytes}, nil
}
func (c *candidateMaterialContext) readBlob(ctx context.Context, req *CandidateFixtureMaterialRequest, src *candidateMaterialSource, out *CandidateFixtureMaterialObservation) (*CandidateFixtureMaterialObservation, error) {
	blob := src.value.Material.Blob
	span, err := candidateChunkSpan(req, blob)
	if err != nil {
		return nil, err
	}
	n := span.last - span.first + 1
	if n > c.budget.MaxChunks || span.fetchedBytes > c.budget.MaxFetchedBytes || c.budget.MaxPackBytes <= 0 {
		return nil, nextwire.ErrPayloadBudget
	}
	c.budget.MaxChunks -= n
	c.budget.MaxFetchedBytes -= span.fetchedBytes
	h := sha512.New384()
	for i := span.first; i <= span.last; i++ {
		data, err := candidateReadChunk(ctx, c.reader, src, blob, i, c.budget.MaxPackBytes)
		if err != nil {
			return nil, err
		}
		start := i * nextwire.MaterialChunkBytes
		from := max(start, span.offset) - start
		to := min(start+uint64(len(data)), span.offset+span.length) - start
		_, _ = h.Write(data[from:to])
		out.FetchedChunks++
		out.FetchedChunkBytes += uint64(len(data))
		out.VerifiedBytes += to - from
		clear(data)
	}
	copy(out.Digest[:], h.Sum(nil))
	if out.VerifiedBytes != span.length || out.FetchedChunkBytes != span.fetchedBytes {
		return nil, ErrReference
	}
	if req.Mode == CandidateMaterialFull && out.Digest != blob.SHA384 {
		return nil, ErrCandidateMaterialDigest
	}
	return out, nil
}
func candidateReadChunk(ctx context.Context, reader candidateObjectReader, src *candidateMaterialSource, blob *nextwire.BlobMaterial, i uint64, maxPackBytes int) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	expected := nextwire.MaterialChunkBytes
	if i+1 == uint64(len(blob.Chunks)) {
		expected = blob.Size - i*nextwire.MaterialChunkBytes
	}
	// The canonical candidate header and authentication framing are small;
	// never read more than this checked chunk size plus a bounded envelope.
	limit := min(maxPackBytes, int(expected)+512)
	pack, err := candidateFetchPack(ctx, reader, src.locator, src.anchor, blob.Chunks[i], nextwire.Material, limit)
	if err != nil {
		return nil, err
	}
	plain, err := candidateOpenPack(pack, blob.DEK, int(expected))
	if err != nil {
		return nil, err
	}
	if uint64(len(plain)) != expected {
		clear(plain)
		return nil, ErrReference
	}
	return plain, nil
}
