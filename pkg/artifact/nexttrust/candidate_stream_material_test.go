//go:build fixture

package nexttrust

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
)

// Actual private synthetic ciphertext-only disk spool; no production
// path or crash guarantee. It never retains all object bytes in memory.
type streamMaterialDiskFixture struct {
	dir                string
	puts, reads        int
	written, readBytes uint64
	failAt             int
	oversize           bool
}

func (s *streamMaterialDiskFixture) path(id nextwire.ObjectID) string {
	return filepath.Join(s.dir, hex.EncodeToString(id[:]))
}
func (s *streamMaterialDiskFixture) PutMaterial(ctx context.Context, id nextwire.ObjectID, raw []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if sha256.Sum256(raw) != [32]byte(id) {
		return ErrReference
	}
	s.puts++
	if s.failAt > 0 && s.puts == s.failAt {
		return io.ErrClosedPipe
	}
	if err := os.WriteFile(s.path(id), raw, 0o600); err != nil {
		return err
	}
	s.written += uint64(len(raw))
	return nil
}
func (s *streamMaterialDiskFixture) ReadMaterial(ctx context.Context, id nextwire.ObjectID, limit int) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if limit <= 0 {
		return nil, nextwire.ErrPayloadBudget
	}
	s.reads++
	if s.oversize {
		return make([]byte, limit+1), nil
	}
	f, e := os.Open(s.path(id))
	if e != nil {
		return nil, e
	}
	defer func() { _ = f.Close() }()
	raw, e := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if e != nil {
		return nil, e
	}
	s.readBytes += uint64(len(raw))
	return raw, nil
}

type streamFixturePattern struct {
	pos, left uint64
	finalEOF  bool
}

func (r *streamFixturePattern) Read(dst []byte) (int, error) {
	if r.left == 0 {
		return 0, io.EOF
	}
	n := int(min(uint64(len(dst)), r.left))
	for i := range n {
		p := r.pos + uint64(i)
		dst[i] = byte((p * 131) ^ (p >> 8) ^ (p >> 22))
	}
	r.pos += uint64(n)
	r.left -= uint64(n)
	if r.finalEOF && r.left == 0 {
		return n, io.EOF
	}
	return n, nil
}
func streamFixtureBudget(size uint64) CandidateCreationBudget {
	const overhead = 1 << 20
	return CandidateCreationBudget{
		Fixture:          CandidateFixtureBudget{MaxPackBytes: int(nextwire.MaterialChunkBytes) + 512, Material: CandidateFixtureMaterialBudget{MaxRequests: 1, MaxChunks: 64, MaxFetchedBytes: size, MaxPackBytes: int(nextwire.MaterialChunkBytes) + 512}},
		MaxMaterialBytes: int(size), MaxChunks: 64, MaxPlanBytes: int(size) + overhead,
	}
}
func streamExpectedHash(size uint64) nextwire.Digest {
	h := sha256.New()
	_, _ = io.CopyBuffer(h, &streamFixturePattern{left: size}, make([]byte, 64<<10))
	var out nextwire.Digest
	copy(out[:], h.Sum(nil))
	return out
}
func TestCandidateStreamedMaterialActualBoundaries(t *testing.T) {
	t.Parallel()
	const chunk = nextwire.MaterialChunkBytes
	w, s := nextwire.WorkspaceID{1}, nextwire.ScopeID{2}
	for _, n := range []uint64{1, chunk - 1, chunk, chunk + 1, 2 * chunk, 2*chunk + 17} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			spool := &streamMaterialDiskFixture{dir: dir}
			b := streamFixtureBudget(n)
			blob, e := candidateAuthorStreamedMaterial(t.Context(), w, s, &streamFixturePattern{left: n, finalEOF: n%2 == 1}, n, spool, b)
			if e != nil || blob == nil {
				t.Fatal(e)
			}
			defer clear(blob.DEK)
			count := int(1 + (n-1)/chunk)
			if blob.Size != n || blob.SHA256 != streamExpectedHash(n) || len(blob.Chunks) != count || spool.puts != count || spool.reads != count || spool.written != spool.readBytes {
				t.Fatal("incorrect streamed size/hash/object accounting")
			}
			files, e := os.ReadDir(dir)
			if e != nil || len(files) != count {
				t.Fatal(e)
			}
			// Reopen independently after initial author-stage readback.
			again := &streamMaterialDiskFixture{dir: dir}
			if e = verifyCandidateStreamedMaterial(t.Context(), w, s, again, blob, b); e != nil || again.reads != count || again.readBytes != spool.written {
				t.Fatal("independent readback", e)
			}
			t.Logf("stream %d bytes %d chunks encrypted %d bytes; independent readback %d", n, count, spool.written, again.readBytes)
		})
	}
}

type streamNoProgress struct{}

func (streamNoProgress) Read([]byte) (int, error) { return 0, nil }

type streamBadCount struct{ n int }

func (r streamBadCount) Read([]byte) (int, error) { return r.n, nil }

type streamLastError struct{ data []byte }

func (r *streamLastError) Read(dst []byte) (int, error) {
	n := copy(dst, r.data)
	r.data = r.data[n:]
	return n, io.ErrClosedPipe
}

type streamEOFProbeError struct{ sent bool }

func (r *streamEOFProbeError) Read(dst []byte) (int, error) {
	if !r.sent {
		r.sent = true
		dst[0] = 1
		return 1, nil
	}
	return 0, io.ErrClosedPipe
}

type streamCancelAfterPut struct {
	*streamMaterialDiskFixture
	cancel context.CancelFunc
}

func (s *streamCancelAfterPut) PutMaterial(ctx context.Context, id nextwire.ObjectID, raw []byte) error {
	if e := s.streamMaterialDiskFixture.PutMaterial(ctx, id, raw); e != nil {
		return e
	}
	s.cancel()
	return nil
}
func TestCandidateStreamedMaterialReaderAndBudgetFailures(t *testing.T) {
	t.Parallel()
	w, s := nextwire.WorkspaceID{1}, nextwire.ScopeID{2}
	type test struct {
		name   string
		r      io.Reader
		size   uint64
		want   error
		change func(*CandidateCreationBudget)
	}
	cases := []test{
		{name: "zero", r: bytes.NewReader(nil), want: artifact.ErrInvalid},
		{name: "short", r: bytes.NewReader([]byte{1}), size: 2, want: io.ErrUnexpectedEOF},
		{name: "extra", r: bytes.NewReader([]byte{1, 2}), size: 1, want: artifact.ErrInvalid},
		{name: "nonEOF-with-last-bytes", r: &streamLastError{data: []byte{1}}, size: 1, want: io.ErrClosedPipe},
		{name: "EOF-probe-error", r: &streamEOFProbeError{}, size: 1, want: io.ErrClosedPipe},
		{name: "no-progress", r: streamNoProgress{}, size: 1, want: io.ErrNoProgress},
		{name: "negative-read", r: streamBadCount{n: -1}, size: 1, want: artifact.ErrInvalid},
		{name: "oversize-read-count", r: streamBadCount{n: 2}, size: 1, want: artifact.ErrInvalid},
		{name: "declared-over-budget", r: streamNoProgress{}, size: 2, want: nextwire.ErrPayloadBudget, change: func(b *CandidateCreationBudget) { b.MaxMaterialBytes = 1 }},
		{name: "plan-bytes", r: bytes.NewReader([]byte{1}), size: 1, want: nextwire.ErrPayloadBudget, change: func(b *CandidateCreationBudget) { b.MaxPlanBytes = 1 }},
		{name: "verify-bytes", r: streamNoProgress{}, size: 2, want: nextwire.ErrPayloadBudget, change: func(b *CandidateCreationBudget) { b.Fixture.Material.MaxFetchedBytes = 1 }},
		{name: "verify-chunks", r: streamNoProgress{}, size: nextwire.MaterialChunkBytes + 1, want: nextwire.ErrPayloadBudget, change: func(b *CandidateCreationBudget) { b.Fixture.Material.MaxChunks = 1 }},
		{name: "chunk-count", r: streamNoProgress{}, size: nextwire.MaterialChunkBytes + 1, want: nextwire.ErrPayloadBudget, change: func(b *CandidateCreationBudget) { b.MaxChunks = 1 }},
	}
	for i := range cases {
		c := &cases[i]
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			b := streamFixtureBudget(c.size)
			if c.change != nil {
				c.change(&b)
			}
			spool := &streamMaterialDiskFixture{dir: t.TempDir()}
			out, e := candidateAuthorStreamedMaterial(t.Context(), w, s, c.r, c.size, spool, b)
			if out != nil || !errors.Is(e, c.want) {
				t.Fatal("partial material admitted", e)
			}
			if spool.reads != 0 {
				t.Fatal("incomplete input reached verification")
			}
		})
	}
	// Cancel before source read and failure after a preceding encrypted
	// staged chunk: neither can yield a checked material result.
	c, cancel := context.WithCancel(t.Context())
	cancel()
	spool := &streamMaterialDiskFixture{dir: t.TempDir()}
	out, e := candidateAuthorStreamedMaterial(c, w, s, streamNoProgress{}, 1, spool, streamFixtureBudget(1))
	if out != nil || !errors.Is(e, context.Canceled) || spool.puts != 0 {
		t.Fatal(e)
	}
	n := nextwire.MaterialChunkBytes + 1
	spool = &streamMaterialDiskFixture{dir: t.TempDir(), failAt: 2}
	out, e = candidateAuthorStreamedMaterial(t.Context(), w, s, &streamFixturePattern{left: n}, n, spool, streamFixtureBudget(n))
	if out != nil || !errors.Is(e, io.ErrClosedPipe) || spool.puts != 2 || spool.reads != 0 {
		t.Fatal("failed spool yielded result", e)
	}
	c, cancel = context.WithCancel(t.Context())
	t.Cleanup(cancel)
	stopped := &streamCancelAfterPut{streamMaterialDiskFixture: &streamMaterialDiskFixture{dir: t.TempDir()}, cancel: cancel}
	out, e = candidateAuthorStreamedMaterial(c, w, s, &streamFixturePattern{left: n}, n, stopped, streamFixtureBudget(n))
	if out != nil || !errors.Is(e, context.Canceled) || stopped.puts != 1 || stopped.reads != 0 {
		t.Fatal("midstream cancellation returned material", e)
	}
	out, e = candidateAuthorStreamedMaterial(t.Context(), w, s, streamNoProgress{}, ^uint64(0), spool, streamFixtureBudget(1))
	if out != nil || !errors.Is(e, nextwire.ErrPayloadBudget) {
		t.Fatal("overflow accepted", e)
	}
	spool = &streamMaterialDiskFixture{dir: t.TempDir(), oversize: true}
	out, e = candidateAuthorStreamedMaterial(t.Context(), w, s, bytes.NewReader([]byte{1}), 1, spool, streamFixtureBudget(1))
	if out != nil || !errors.Is(e, nextwire.ErrPayloadBudget) || spool.reads != 1 {
		t.Fatal("oversized stage readback accepted", e)
	}
}

func TestCandidateStreamedMaterialTamperAndOrdering(t *testing.T) {
	t.Parallel()
	w, s := nextwire.WorkspaceID{1}, nextwire.ScopeID{2}
	n := 2*nextwire.MaterialChunkBytes + 3
	b := streamFixtureBudget(n)
	spool := &streamMaterialDiskFixture{dir: t.TempDir()}
	blob, e := candidateAuthorStreamedMaterial(t.Context(), w, s, &streamFixturePattern{left: n}, n, spool, b)
	if e != nil {
		t.Fatal(e)
	}
	defer clear(blob.DEK)
	reject := func(v *nextwire.BlobMaterial, scope nextwire.ScopeID) {
		t.Helper()
		if e := verifyCandidateStreamedMaterial(t.Context(), w, scope, spool, v, b); e == nil {
			t.Fatal("malformed staged material accepted")
		}
	}
	bad := *blob
	bad.SHA256[0] ^= 1
	reject(&bad, s)
	bad = *blob
	bad.Chunks = slices.Clone(blob.Chunks)
	bad.Chunks[0], bad.Chunks[1] = bad.Chunks[1], bad.Chunks[0]
	reject(&bad, s)
	bad = *blob
	bad.Chunks = slices.Clone(blob.Chunks)
	bad.Chunks[2] = bad.Chunks[0]
	reject(&bad, s)
	reject(blob, nextwire.ScopeID{3})
	path := spool.path(blob.Chunks[2])
	raw, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	p, _, e := nextwire.DecodePack(raw, b.Fixture.MaxPackBytes)
	if e != nil {
		t.Fatal(e)
	}
	// Synthetic malformed canonical pack with computed object ID but
	// altered encrypted payload. Content hash alone is not AEAD proof.
	p.Payload[len(p.Payload)-1] ^= 1
	mut, mutID, e := nextwire.EncodePack(w, s, nextwire.Material, p.Payload, b.Fixture.MaxPackBytes)
	if e != nil || spool.PutMaterial(t.Context(), mutID, mut) != nil {
		t.Fatal(e)
	}
	bad = *blob
	bad.Chunks = slices.Clone(blob.Chunks)
	bad.Chunks[2] = mutID
	reject(&bad, s)
	// Correct payload under wrong content context also refused.
	wrong, wrongID, e := nextwire.EncodePack(w, nextwire.ScopeID{3}, nextwire.Material, p.Payload, b.Fixture.MaxPackBytes)
	if e != nil || spool.PutMaterial(t.Context(), wrongID, wrong) != nil {
		t.Fatal(e)
	}
	bad.Chunks[2] = wrongID
	reject(&bad, s)
	if e = os.WriteFile(path, raw[:len(raw)-1], 0o600); e != nil {
		t.Fatal(e)
	}
	reject(blob, s)
	if e = os.Remove(path); e != nil {
		t.Fatal(e)
	}
	reject(blob, s)
	if e = os.WriteFile(path, raw, 0o600); e != nil {
		t.Fatal(e)
	}
	if e = verifyCandidateStreamedMaterial(t.Context(), w, s, spool, blob, b); e != nil {
		t.Fatal("restored exact material refused", e)
	}
}

func TestCandidateStreamedMaterialAllowsRepeatedFullChunk(t *testing.T) {
	t.Parallel()
	w, s := nextwire.WorkspaceID{1}, nextwire.ScopeID{2}
	n := nextwire.MaterialChunkBytes
	spool := &streamMaterialDiskFixture{dir: t.TempDir()}
	one, e := candidateAuthorStreamedMaterial(t.Context(), w, s, &streamFixturePattern{left: n}, n, spool, streamFixtureBudget(n))
	if e != nil || one == nil {
		t.Fatal(e)
	}
	defer clear(one.DEK)
	h := sha256.New()
	buf := make([]byte, 64<<10)
	for range 2 {
		if _, e = io.CopyBuffer(h, &streamFixturePattern{left: n}, buf); e != nil {
			t.Fatal(e)
		}
	}
	repeated := *one
	repeated.Size = 2 * n
	repeated.Chunks = []nextwire.ObjectID{one.Chunks[0], one.Chunks[0]}
	copy(repeated.SHA256[:], h.Sum(nil))
	if e = verifyCandidateStreamedMaterial(t.Context(), w, s, spool, &repeated, streamFixtureBudget(2*n)); e != nil {
		t.Fatal("valid repeated full digest refused", e)
	}
}

// Distinct one-shot process benchmarks for 8/32/64 MiB. Input reader
// generates bytes, never allocates the full payload; disk spool only
// ciphertext and verified readback. Measure maxRSS externally using
// the same built binary/settings; not production provider timing.
func BenchmarkCandidateStreamedMaterial(b *testing.B) {
	for _, mib := range []uint64{8, 32, 64} {
		b.Run(fmt.Sprint(mib), func(b *testing.B) {
			n := mib << 20
			budget := streamFixtureBudget(n)
			dir := b.TempDir()
			b.SetBytes(int64(n))
			b.ReportAllocs()
			expected := streamExpectedHash(n)
			b.ResetTimer()
			for range b.N {
				spool := &streamMaterialDiskFixture{dir: dir}
				blob, e := candidateAuthorStreamedMaterial(b.Context(), nextwire.WorkspaceID{1}, nextwire.ScopeID{2}, &streamFixturePattern{left: n}, n, spool, budget)
				if e != nil || blob == nil || spool.written != spool.readBytes || blob.Size != n || blob.SHA256 != expected {
					b.Fatal(e)
				}
				clear(blob.DEK)
				for _, id := range blob.Chunks {
					if e = os.Remove(spool.path(id)); e != nil {
						b.Fatal(e)
					}
				}
			}
		})
	}
}

// Comparison only: existing buffered material author consumes the
// same generated input in a full byte slice and produces all encrypted
// chunks in memory. Apply the identical actual ciphertext spool and
// independent readback. This is a synthetic material-helper benchmark,
// not a signed Anchor, application or production provider workload.
func BenchmarkCandidateBufferedMaterialComparable(b *testing.B) {
	for _, mib := range []uint64{8, 32, 64} {
		b.Run(fmt.Sprint(mib), func(b *testing.B) {
			n := mib << 20
			budget := streamFixtureBudget(n)
			dir := b.TempDir()
			b.SetBytes(int64(n))
			b.ReportAllocs()
			w, s := nextwire.WorkspaceID{1}, nextwire.ScopeID{2}
			a := &AnchorProof{body: &nextwire.Anchor{Workspace: w, Scope: s}}
			type bufferedResult struct {
				value  *nextwire.ArtifactValue
				chunks [][]byte
			}
			expected := streamExpectedHash(n)
			b.ResetTimer()
			for range b.N {
				data := make([]byte, int(n))
				if _, e := io.ReadFull(&streamFixturePattern{left: n}, data); e != nil {
					b.Fatal(e)
				}
				result, e := secretmem.Run(func() (bufferedResult, error) {
					v, chunks, e := candidateAuthorMaterial(b.Context(), a, &CandidateCreationInput{Data: data, Blob: true}, budget)
					return bufferedResult{v, chunks}, e
				})
				clear(data)
				data = nil
				if e != nil || result.value == nil || result.value.Material.Blob == nil {
					b.Fatal(e)
				}
				blob := result.value.Material.Blob
				spool := &streamMaterialDiskFixture{dir: dir}
				for i, raw := range result.chunks {
					if e = spool.PutMaterial(b.Context(), blob.Chunks[i], raw); e != nil {
						b.Fatal(e)
					}
				}
				result.chunks = nil
				if e = verifyCandidateStreamedMaterial(b.Context(), w, s, spool, blob, budget); e != nil || spool.written != spool.readBytes || blob.Size != n || blob.SHA256 != expected {
					b.Fatal(e)
				}
				clear(blob.DEK)
				for _, id := range blob.Chunks {
					if e = os.Remove(spool.path(id)); e != nil {
						b.Fatal(e)
					}
				}
			}
		})
	}
}
