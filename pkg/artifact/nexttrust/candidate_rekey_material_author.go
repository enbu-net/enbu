package nexttrust

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha512"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/internal/nextcandidate"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// candidateAuthorRekeyMaterial rewrites exactly one verified live blob
// representation. The old ciphertext is never deleted. Plaintext is
// streamed one bounded chunk at a time, and the complete content hash is
// checked before the new ciphertext can be returned.
func candidateAuthorRekeyMaterial(ctx context.Context, reader candidateObjectReader, src *candidateMaterialSource, b CandidateFirstCutBudget) (*nextwire.BlobMaterial, [][]byte, error) {
	old := src.value.Material.Blob
	if old == nil || old.Size == 0 || uint64(len(old.Chunks)) != 1+(old.Size-1)/nextwire.MaterialChunkBytes {
		return nil, nil, artifact.ErrInvalid
	}
	maxBytes := b.MaxMaterialBytes
	if maxBytes < 0 || len(old.Chunks) > b.MaxChunks || old.Size > uint64(maxBytes) {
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
	out := &nextwire.BlobMaterial{Size: old.Size, SHA384: old.SHA384, DEK: dek, Chunks: make([]nextwire.ObjectID, 0, len(old.Chunks))}
	h := sha512.New384()
	chunks := make([][]byte, 0, len(old.Chunks))
	remaining := b.MaxPlanBytes
	for i := range old.Chunks {
		plain, err := candidateReadChunk(ctx, reader, src, old, uint64(i), b.Fixture.MaxPackBytes)
		if err != nil {
			return nil, nil, err
		}
		_, _ = h.Write(plain)
		raw, id, err := nextcandidate.SealPack(src.anchor.body.Workspace, src.anchor.body.Scope, nextwire.Material, dek, plain, int(nextwire.MaterialChunkBytes), b.Fixture.MaxPackBytes)
		clear(plain)
		if err != nil {
			return nil, nil, err
		}
		if len(raw) > remaining {
			return nil, nil, nextwire.ErrPayloadBudget
		}
		remaining -= len(raw)
		chunks = append(chunks, raw)
		out.Chunks = append(out.Chunks, id)
	}
	if !bytes.Equal(h.Sum(nil), old.SHA384[:]) {
		return nil, nil, ErrCandidateMaterialDigest
	}
	if !candidateRekeyRepresentation(old, out) {
		return nil, nil, ErrCandidateMembershipTransition
	}
	keep = true
	return out, chunks, nil
}

func candidateRekeyRepresentation(a, z *nextwire.BlobMaterial) bool {
	if a == nil || z == nil || a.Size == 0 || a.Size != z.Size || a.SHA384 != z.SHA384 || len(a.DEK) != 32 || len(z.DEK) != 32 || bytes.Equal(a.DEK, z.DEK) ||
		uint64(len(a.Chunks)) != 1+(a.Size-1)/nextwire.MaterialChunkBytes || len(z.Chunks) != len(a.Chunks) {
		return false
	}
	// A repeated old digest is legal. Every new ciphertext is distinct
	// from all old ciphertext, not merely from its corresponding position.
	old := make(map[nextwire.ObjectID]struct{}, len(a.Chunks))
	for _, id := range a.Chunks {
		old[id] = struct{}{}
	}
	for _, id := range z.Chunks {
		if _, ok := old[id]; ok {
			return false
		}
	}
	return true
}
func candidateReplaceMaterial(core *replayCoreResult, id nextwire.VersionID, rekey *nextwire.BlobMaterial) (*replayCoreResult, error) {
	replacement := *core
	replacement.live = slices.Clone(core.live)
	before := candidateFindVersion(replacement.live, id)
	if before == nil || before.Value == nil || before.Previous != nil || !candidateRekeyRepresentation(before.Value.Material.Blob, rekey) {
		return nil, ErrCandidateMembershipTransition
	}
	value := *before.Value
	value.Material.Blob = rekey
	before.Value = &value
	return &replacement, nil
}
