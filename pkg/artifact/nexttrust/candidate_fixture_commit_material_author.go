package nexttrust

import (
	"context"
	"crypto/rand"
	"crypto/sha512"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/internal/nextcandidate"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func candidateAuthorMaterial(ctx context.Context, a *AnchorProof, req *CandidateCreationInput, b CandidateCreationBudget) (*nextwire.ArtifactValue, [][]byte, error) {
	value := &nextwire.ArtifactValue{Metadata: req.Metadata}
	if !req.Blob {
		if len(req.Data) > b.Fixture.Payload.MaxBytes {
			return nil, nil, nextwire.ErrPayloadBudget
		}
		value.Material.Inline = append([]byte{}, req.Data...)
		return value, nil, nil
	}
	if len(req.Data) == 0 {
		return nil, nil, artifact.ErrInvalid
	}
	const chunkSize = int(nextwire.MaterialChunkBytes)
	count := 1 + (len(req.Data)-1)/chunkSize
	if count > b.MaxChunks {
		return nil, nil, nextwire.ErrPayloadBudget
	}
	dek := make([]byte, 32)
	if _, err := rand.Read(dek); err != nil {
		return nil, nil, err
	}
	keep := false
	defer func() {
		if !keep {
			clear(dek)
		}
	}()
	blob := &nextwire.BlobMaterial{Size: uint64(len(req.Data)), SHA384: artifact.Digest(sha512.Sum384(req.Data)), DEK: dek, Chunks: make([]nextwire.ObjectID, 0, count)}
	chunks := make([][]byte, 0, count)
	remaining := b.MaxPlanBytes
	for start := 0; start < len(req.Data); {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		end := start + min(chunkSize, len(req.Data)-start)
		raw, id, err := nextcandidate.SealPack(a.body.Workspace, a.body.Scope, nextwire.Material, dek, req.Data[start:end], chunkSize, b.Fixture.MaxPackBytes)
		if err != nil {
			return nil, nil, err
		}
		if len(raw) > remaining {
			return nil, nil, nextwire.ErrPayloadBudget
		}
		remaining -= len(raw)
		chunks = append(chunks, raw)
		blob.Chunks = append(blob.Chunks, id)
		start = end
	}
	keep = true
	value.Material.Blob = blob
	return value, chunks, nil
}
