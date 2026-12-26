package nexttrust

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"io"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/internal/nextcandidate"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
)

// candidateMaterialSpool is an isolated ciphertext-only stage witness.
// It is not a durable pending receipt, provider, writer authorization
// or cleanup contract. Read must respect the passed byte bound; the
// verifier independently rejects an oversized returned value.
type candidateMaterialSpool interface {
	PutMaterial(ctx context.Context, id nextwire.ObjectID, raw []byte) error
	ReadMaterial(ctx context.Context, id nextwire.ObjectID, limit int) ([]byte, error)
}

const candidateStreamNoProgress = 16

func candidateStreamChunkCount(size uint64, b CandidateCreationBudget) (int, error) {
	if size == 0 {
		return 0, artifact.ErrInvalid
	}
	// Count without adding to an untrusted uint64 size. Existing
	// candidate creation and verifier resource limits remain in force.
	count := 1 + (size-1)/nextwire.MaterialChunkBytes
	m := b.Fixture.Material
	if b.MaxMaterialBytes < 0 || size > uint64(b.MaxMaterialBytes) || b.MaxChunks < 1 || b.MaxChunks > 4096 || count > uint64(b.MaxChunks) || b.MaxPlanBytes <= 0 || b.Fixture.MaxPackBytes <= 0 || m.MaxRequests < 1 || count > m.MaxChunks || size > m.MaxFetchedBytes || m.MaxPackBytes <= 0 {
		return 0, nextwire.ErrPayloadBudget
	}
	if count > 4096 {
		return 0, nextwire.ErrPayloadBudget
	}
	return int(count), nil
}

// candidateStreamReadExact reads exactly len(dst) bytes with checked
// reader progress. A non-EOF error is fatal even when accompanied by
// the last declared byte. EOF may accompany an exactly filled final
// chunk; the caller requires EOF across the complete declared size.
func candidateStreamReadExact(ctx context.Context, r io.Reader, dst []byte) (bool, error) {
	pos, empty := 0, 0
	for pos < len(dst) {
		if e := ctx.Err(); e != nil {
			return false, e
		}
		n, e := r.Read(dst[pos:])
		if n < 0 || n > len(dst)-pos {
			return false, artifact.ErrInvalid
		}
		pos += n
		if e != nil {
			if e == io.EOF {
				if pos == len(dst) {
					return true, nil
				}
				return false, io.ErrUnexpectedEOF
			}
			return false, e
		}
		if n == 0 {
			empty++
			if empty >= candidateStreamNoProgress {
				return false, io.ErrNoProgress
			}
		} else {
			empty = 0
		}
	}
	return false, nil
}
func candidateStreamRequireEOF(ctx context.Context, r io.Reader) error {
	var extra [1]byte
	for range candidateStreamNoProgress {
		if e := ctx.Err(); e != nil {
			return e
		}
		n, e := r.Read(extra[:])
		clear(extra[:])
		if n != 0 {
			return artifact.ErrInvalid
		}
		if e == io.EOF {
			return nil
		}
		if e != nil {
			return e
		}
	}
	return io.ErrNoProgress
}

// candidateAuthorStreamedMaterial is a low-level material-only
// feasibility primitive. Its internal BlobMaterial includes a DEK;
// the eventual caller must put it only into encrypted Changes and
// clear it after use. No raw key exposed to a public app/shell. No
// signing, authorization, publication or persistence claim. Input
// reader is caller-owned and may block like normal io.Reader.
func candidateAuthorStreamedMaterial(ctx context.Context, workspace nextwire.WorkspaceID, scope nextwire.ScopeID, r io.Reader, size uint64, spool candidateMaterialSpool, b CandidateCreationBudget) (*nextwire.BlobMaterial, error) {
	if r == nil || spool == nil || workspace == (nextwire.WorkspaceID{}) || scope == (nextwire.ScopeID{}) {
		return nil, artifact.ErrInvalid
	}
	count, err := candidateStreamChunkCount(size, b)
	if err != nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	return secretmem.Run(func() (*nextwire.BlobMaterial, error) {
		dek := make([]byte, 32)
		keep := false
		defer func() {
			if !keep {
				clear(dek)
			}
		}()
		if _, err := rand.Read(dek); err != nil {
			return nil, err
		}
		blob := &nextwire.BlobMaterial{Size: size, DEK: dek, Chunks: make([]nextwire.ObjectID, 0, count)}
		if err = candidateSealStreamedChunks(ctx, workspace, scope, r, spool, blob, b); err != nil {
			return nil, err
		}
		// Independent fresh staged readback after complete input.
		// No material returned from a partial/corrupt ciphertext stage.
		if err = verifyCandidateStreamedMaterialInner(ctx, workspace, scope, spool, blob, b); err != nil {
			return nil, err
		}
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		keep = true
		return blob, nil
	})
}

// Seal each bounded chunk and accumulate only the material digest and
// ordered content IDs; a caller-owned spool receives ciphertext only.
func candidateSealStreamedChunks(ctx context.Context, workspace nextwire.WorkspaceID, scope nextwire.ScopeID, r io.Reader, spool candidateMaterialSpool, blob *nextwire.BlobMaterial, b CandidateCreationBudget) error {
	h := sha256.New()
	buf := make([]byte, int(min(blob.Size, nextwire.MaterialChunkBytes)))
	defer clear(buf)
	left, planLeft := blob.Size, b.MaxPlanBytes
	eof := false
	var err error
	for left > 0 {
		n := int(min(left, nextwire.MaterialChunkBytes))
		eof, err = candidateStreamReadExact(ctx, r, buf[:n])
		if err != nil {
			return err
		}
		left -= uint64(n)
		if eof && left != 0 {
			return io.ErrUnexpectedEOF
		}
		_, _ = h.Write(buf[:n])
		// Same normative pack, nonce, AAD, DEK and 4MiB limit
		// as existing author; no new format or primitive.
		limit := min(b.Fixture.MaxPackBytes, b.Fixture.Material.MaxPackBytes, n+512)
		raw, id, e := nextcandidate.SealPack(workspace, scope, nextwire.Material, blob.DEK, buf[:n], int(nextwire.MaterialChunkBytes), limit)
		clear(buf[:n])
		if e != nil {
			return e
		}
		if len(raw) > planLeft {
			return nextwire.ErrPayloadBudget
		}
		planLeft -= len(raw)
		if e = ctx.Err(); e != nil {
			return e
		}
		if e = spool.PutMaterial(ctx, id, raw); e != nil {
			return e
		}
		blob.Chunks = append(blob.Chunks, id)
	}
	if !eof {
		if err = candidateStreamRequireEOF(ctx, r); err != nil {
			return err
		}
	}
	copy(blob.SHA256[:], h.Sum(nil))
	return nil
}

// verifyCandidateStreamedMaterial reopens every exact ciphertext
// object, independently checks the canonical wire identity and AEAD,
// exact chunk length/order, aggregate plaintext SHA256 and budgets.
// This is not authority proof or persistence/GC acceptance.
func verifyCandidateStreamedMaterial(ctx context.Context, workspace nextwire.WorkspaceID, scope nextwire.ScopeID, spool candidateMaterialSpool, blob *nextwire.BlobMaterial, b CandidateCreationBudget) error {
	_, err := secretmem.Run(func() (struct{}, error) {
		return struct{}{}, verifyCandidateStreamedMaterialInner(ctx, workspace, scope, spool, blob, b)
	})
	return err
}
func verifyCandidateStreamedMaterialInner(ctx context.Context, workspace nextwire.WorkspaceID, scope nextwire.ScopeID, spool candidateMaterialSpool, blob *nextwire.BlobMaterial, b CandidateCreationBudget) error {
	if spool == nil || blob == nil || len(blob.DEK) != 32 || workspace == (nextwire.WorkspaceID{}) || scope == (nextwire.ScopeID{}) {
		return artifact.ErrInvalid
	}
	count, err := candidateStreamChunkCount(blob.Size, b)
	if err != nil {
		return err
	}
	if len(blob.Chunks) != count {
		return artifact.ErrInvalid
	}
	h := sha256.New()
	left, planLeft := blob.Size, b.MaxPlanBytes
	for _, id := range blob.Chunks {
		if err := ctx.Err(); err != nil {
			return err
		}
		expected := int(min(left, nextwire.MaterialChunkBytes))
		limit := min(b.Fixture.MaxPackBytes, b.Fixture.Material.MaxPackBytes, expected+512, planLeft)
		if limit <= 0 {
			return nextwire.ErrPayloadBudget
		}
		raw, e := spool.ReadMaterial(ctx, id, limit)
		if e != nil {
			return e
		}
		if len(raw) == 0 || len(raw) > limit {
			return nextwire.ErrPayloadBudget
		}
		planLeft -= len(raw)
		p, got, e := nextwire.DecodePack(raw, limit)
		if e != nil {
			return e
		}
		if got != id || p.Workspace != workspace || p.Scope != scope || p.Content != nextwire.Material {
			return ErrReference
		}
		plain, e := candidateOpenPack(p, blob.DEK, expected)
		if e != nil {
			return e
		}
		if len(plain) != expected {
			clear(plain)
			return ErrReference
		}
		_, _ = h.Write(plain)
		clear(plain)
		left -= uint64(expected)
	}
	var got nextwire.Digest
	copy(got[:], h.Sum(nil))
	if left != 0 || got != blob.SHA256 {
		return ErrCandidateMaterialDigest
	}
	return ctx.Err()
}
