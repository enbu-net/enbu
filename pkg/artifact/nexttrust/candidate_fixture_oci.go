package nexttrust

import (
	"context"
	"crypto/sha256"
	"encoding/hex"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
)

// CandidateOCIManifestID is the digest of an actual OCI manifest, not of
// the fixture descriptor index, a protocol object or a GHCR package version.
type CandidateOCIManifestID [32]byte
type CandidateOCIRootBinding struct {
	Locator  CandidateFixtureLocator
	Manifest CandidateOCIManifestID
}
type CandidateOCIBudget struct{ MaxRoots, MaxManifestBytes, MaxObjectsPerRoot int }

// CandidateOCITransport supplies *untrusted* raw bytes and descriptor
// metadata from an imperative adapter. Every digest, size, manifest
// context and protocol object is independently verified in this package.
type CandidateOCITransport interface {
	ReadManifest(ctx context.Context, placement CandidateFixturePlacement, id CandidateOCIManifestID, maxBytes int) (ocispec.Descriptor, []byte, error)
	ReadBlob(ctx context.Context, placement CandidateFixturePlacement, descriptor *ocispec.Descriptor, maxBytes int) ([]byte, error)
}
type CandidateFixtureOCIReader struct {
	transport CandidateOCITransport
	bindings  map[CandidateFixtureLocator]CandidateOCIManifestID
	budget    CandidateOCIBudget
}
type candidateOCIReadSession struct {
	source    *CandidateFixtureOCIReader
	manifests map[CandidateFixtureLocator]map[nextwire.ObjectID]ocispec.Descriptor
}

// NewCandidateFixtureOCIReader checks the synthetic root bindings.
// The transport cannot supply an authorization proof, key, decrypted
// plaintext, or object owner assertion. A new replay gets a fresh
// verified manifest cache. No persistent access is inferred.
func NewCandidateFixtureOCIReader(transport CandidateOCITransport, bindings []CandidateOCIRootBinding, budget CandidateOCIBudget) (*CandidateFixtureOCIReader, error) {
	if transport == nil || len(bindings) > budget.MaxRoots || budget.MaxManifestBytes <= 0 || budget.MaxManifestBytes > 64<<20 || budget.MaxObjectsPerRoot <= 0 {
		return nil, artifact.ErrInvalid
	}
	r := &CandidateFixtureOCIReader{transport: transport, bindings: make(map[CandidateFixtureLocator]CandidateOCIManifestID, len(bindings)), budget: budget}
	seenRoots := make(map[CandidateFixtureRootID]bool, len(bindings))
	for i := range bindings {
		b := &bindings[i]
		loc := &b.Locator
		if err := candidateOwner(loc, loc.Owner, loc.Role); err != nil {
			return nil, err
		}
		if loc.Root != fixtureRootAddress(loc.Role, loc.Owner) {
			return nil, ErrReference
		}
		if seenRoots[loc.Root] {
			return nil, artifact.ErrInvalid
		}
		seenRoots[loc.Root] = true
		r.bindings[*loc] = b.Manifest
	}
	return r, nil
}
func (r *CandidateFixtureOCIReader) candidateOperation() (candidateObjectReader, error) {
	if r == nil || r.bindings == nil {
		return nil, artifact.ErrInvalid
	}
	return &candidateOCIReadSession{source: r, manifests: make(map[CandidateFixtureLocator]map[nextwire.ObjectID]ocispec.Descriptor)}, nil
}

// ReadExactObject starts a separate read session for a single object.
func (r *CandidateFixtureOCIReader) ReadExactObject(ctx context.Context, loc *CandidateFixtureLocator, id nextwire.ObjectID, maxBytes int) ([]byte, error) {
	s, err := r.candidateOperation()
	if err != nil {
		return nil, err
	}
	return s.Get(ctx, loc, id, maxBytes)
}

// ReadObjectWithoutOwnership fetches a blob by its object ID alone, with
// no root manifest: the ID is the digest OCI addresses the blob by. The size
// is an untrusted transport hint. It establishes neither an owning root nor
// availability, authorization or retention.
func (r *CandidateFixtureOCIReader) ReadObjectWithoutOwnership(ctx context.Context, placement CandidateFixturePlacement, id nextwire.ObjectID, size int64, maxBytes int) ([]byte, error) {
	if r == nil || r.transport == nil || size <= 0 || (placement != CandidateFixtureControl && placement != CandidateFixtureData) {
		return nil, artifact.ErrInvalid
	}
	if size > int64(maxBytes) {
		return nil, nextwire.ErrPayloadBudget
	}
	d := ocispec.Descriptor{MediaType: candidateObjectMedia, Digest: digest.NewDigestFromEncoded(digest.SHA256, hex.EncodeToString(id[:])), Size: size}
	readDesc := d
	wire, err := r.transport.ReadBlob(ctx, placement, &readDesc, maxBytes)
	if err != nil {
		return nil, err
	}
	if err = candidateCheckDescriptor(wire, &d, maxBytes); err != nil {
		return nil, err
	}
	return wire, nil
}

func (s *candidateOCIReadSession) Get(ctx context.Context, loc *CandidateFixtureLocator, id nextwire.ObjectID, maxBytes int) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if loc == nil {
		return nil, artifact.ErrInvalid
	}
	manifest, ok := s.source.bindings[*loc]
	if !ok {
		return nil, ErrFixtureObjectMissing
	}
	descriptors, ok := s.manifests[*loc]
	if !ok {
		var err error
		descriptors, err = candidateFetchOCIManifest(ctx, s.source.transport, loc, manifest, s.source.budget)
		if err != nil {
			return nil, err
		}
		s.manifests[*loc] = descriptors
	}
	d, ok := descriptors[id]
	if !ok {
		return nil, ErrFixtureObjectMissing
	}
	if d.Size <= 0 || d.Size > int64(maxBytes) {
		return nil, nextwire.ErrPayloadBudget
	}
	// Copy the descriptor before calling the shell. Verification uses the
	// originally checked fields, never caller-mutated descriptor metadata.
	// Its digest is the object ID, so checking it checks the ID.
	readDesc := d
	wire, err := s.source.transport.ReadBlob(ctx, loc.Placement, &readDesc, maxBytes)
	if err != nil {
		return nil, err
	}
	if err = candidateCheckDescriptor(wire, &d, maxBytes); err != nil {
		return nil, err
	}
	return wire, nil
}
func candidateCheckDescriptor(wire []byte, d *ocispec.Descriptor, maxBytes int) error {
	if d.Size <= 0 || d.Size > int64(maxBytes) {
		return nextwire.ErrPayloadBudget
	}
	if int64(len(wire)) != d.Size || digest.FromBytes(wire) != d.Digest {
		return ErrReference
	}
	return nil
}
func candidateFetchOCIManifest(ctx context.Context, transport CandidateOCITransport, loc *CandidateFixtureLocator, id CandidateOCIManifestID, budget CandidateOCIBudget) (map[nextwire.ObjectID]ocispec.Descriptor, error) {
	expected := digest.NewDigestFromEncoded(digest.SHA256, hex.EncodeToString(id[:]))
	d, raw, err := transport.ReadManifest(ctx, loc.Placement, id, budget.MaxManifestBytes)
	if err != nil {
		return nil, err
	}
	if d.Digest != expected || d.MediaType != ocispec.MediaTypeImageManifest {
		return nil, ErrReference
	}
	if err = candidateCheckDescriptor(raw, &d, budget.MaxManifestBytes); err != nil {
		return nil, err
	}
	if CandidateOCIManifestID(sha256.Sum256(raw)) != id {
		return nil, ErrReference
	}
	return candidateDecodeOCIManifest(raw, loc, budget)
}
