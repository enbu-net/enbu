package nexttrust

import (
	"bytes"
	"context"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
)

// CandidateStreamedPublicationShape is detached descriptor-only physical
// data: fixed config, signed/encrypted prefix, and ordered unique Material
// IDs/descriptors, not a proof or buffered material bundle.
type CandidateStreamedPublicationShape struct {
	Binding       CandidateOCIRootBinding
	Manifest      ocispec.Descriptor
	ManifestBytes []byte
	Prefix        []CandidateOCIFixtureBlob
	Materials     []CandidateStreamedPublicationMaterial
}

type CandidateStreamedPublicationMaterial struct {
	Object     nextwire.ObjectID
	Descriptor ocispec.Descriptor
}

// PublicationShape derives the exact physical root from genuine fresh
// signed intent verification. It carries no signer, keys, material bytes
// or future availability; shell must recheck individual bytes before PUT.
func (p *VerifiedCandidateStreamedIntent) PublicationShape() (*CandidateStreamedPublicationShape, error) {
	if p == nil || p.reopened == nil || p.reopened.checked == nil || len(p.wire) == 0 {
		return nil, artifact.ErrInvalid
	}
	c := p.reopened.checked
	r := c.root
	if r == nil || r.encoding == nil || len(r.layers) < 2 || len(r.layers) != len(r.inventory) {
		return nil, artifact.ErrInvalid
	}
	materials := make([]CandidateStreamedPublicationMaterial, len(r.layers)-2)
	for i := range materials {
		materials[i] = CandidateStreamedPublicationMaterial{Object: r.inventory[i+2].Object, Descriptor: r.layers[i+2]}
	}
	return &CandidateStreamedPublicationShape{
		Binding: r.encoding.binding, Manifest: r.encoding.manifest,
		ManifestBytes: bytes.Clone(r.encoding.wire),
		Prefix: []CandidateOCIFixtureBlob{
			{Descriptor: candidateFixtureOCIConfig(), Bytes: []byte("{}")},
			{Descriptor: r.layers[0], Bytes: bytes.Clone(c.record)},
			{Descriptor: r.layers[1], Bytes: bytes.Clone(c.changes)},
		},
		Materials: materials,
	}, nil
}

// A published Material spool is a fresh operation-local exact owner
// reader. No verified byte cache survives or material is staged again.
type candidatePublishedStreamedSpool struct {
	reader *candidateOCIReadSession
	root   CandidateFixtureLocator
}

func (s *candidatePublishedStreamedSpool) ReadMaterial(ctx context.Context, id nextwire.ObjectID, limit int) ([]byte, error) {
	return s.reader.Get(ctx, &s.root, id, limit)
}

func candidatePublishedStreamedReader(ctx context.Context, transport CandidateOCITransport, shape *CandidateStreamedPublicationShape, oci CandidateOCIBudget) (*candidatePublishedStreamedSpool, error) {
	reader, err := NewCandidateFixtureOCIReader(transport, []CandidateOCIRootBinding{shape.Binding}, oci)
	if err != nil {
		return nil, err
	}
	loc := shape.Binding.Locator
	d, raw, err := transport.ReadManifest(ctx, loc.Placement, shape.Binding.Manifest, oci.MaxManifestBytes)
	if err != nil {
		return nil, err
	}
	if d.Digest != shape.Manifest.Digest || d.Size != shape.Manifest.Size || d.MediaType != shape.Manifest.MediaType || !bytes.Equal(raw, shape.ManifestBytes) {
		return nil, ErrReference
	}
	if err = candidateCheckDescriptor(raw, &d, oci.MaxManifestBytes); err != nil {
		return nil, err
	}
	descs, err := candidateDecodeOCIManifest(raw, &loc, oci)
	if err != nil {
		return nil, err
	}
	// Cache only descriptors derived from actual freshly checked
	// exact manifest, scoped to this one independent operation.
	session := &candidateOCIReadSession{source: reader, manifests: map[CandidateFixtureLocator]map[nextwire.ObjectID]ocispec.Descriptor{loc: descs}}
	return &candidatePublishedStreamedSpool{reader: session, root: loc}, nil
}

func candidateVerifyPublishedStreamedPrefix(ctx context.Context, transport CandidateOCITransport, remote *candidatePublishedStreamedSpool, shape *CandidateStreamedPublicationShape, b CandidateCreationBudget) error {
	config := candidateFixtureOCIConfig()
	readConfig := config
	raw, err := transport.ReadBlob(ctx, remote.root.Placement, &readConfig, len(shape.Prefix[0].Bytes))
	if err != nil {
		return err
	}
	if err = candidateCheckDescriptor(raw, &config, len(shape.Prefix[0].Bytes)); err != nil || !bytes.Equal(raw, shape.Prefix[0].Bytes) {
		return ErrReference
	}
	loc := remote.root
	commit, err := remote.reader.Get(ctx, &loc, loc.Owner.Object, b.Fixture.MaxRecordBytes)
	if err != nil {
		return err
	}
	if !bytes.Equal(commit, shape.Prefix[1].Bytes) {
		return ErrReference
	}
	decoded, err := nextwire.DecodeCommit(commit, b.Fixture.MaxRecordBytes)
	if err != nil {
		return err
	}
	changes, err := remote.reader.Get(ctx, &loc, decoded.Commit.Changes, b.Fixture.MaxPackBytes)
	if err != nil {
		return err
	}
	if !bytes.Equal(changes, shape.Prefix[2].Bytes) {
		return ErrReference
	}
	return nil
}

// VerifyPublishedCandidateStreamedIntent independently checks actual
// manifest/config/prefix and uses only actual freshly published Material
// reads for signerless authenticated recovery against the explicit prior
// accepted position. It never accepts local spool bytes as remote proof.
func VerifyPublishedCandidateStreamedIntent(ctx context.Context, transport CandidateOCITransport, prior *CandidateDeltaFixtureReader, in *CandidateScaleMemberWriterInput, expected *VerifiedCandidateStreamedIntent, b CandidateCreationBudget, oci CandidateOCIBudget, limit int) error {
	if transport == nil || prior == nil || in == nil {
		return artifact.ErrInvalid
	}
	shape, err := expected.PublicationShape()
	if err != nil {
		return err
	}
	remote, err := candidatePublishedStreamedReader(ctx, transport, shape, oci)
	if err != nil {
		return err
	}
	if err = candidateVerifyPublishedStreamedPrefix(ctx, transport, remote, shape, b); err != nil {
		return err
	}
	wire, err := expected.Wire()
	if err != nil {
		return err
	}
	actual, err := RecoverCandidateStreamedIntent(ctx, prior, in, wire, remote, b, oci, limit)
	if err != nil {
		return err
	}
	return candidateEqualPublishedStreamedIntent(actual, expected)
}

func candidateEqualPublishedStreamedIntent(actual, expected *VerifiedCandidateStreamedIntent) error {
	one, err := actual.Reopened()
	if err != nil {
		return err
	}
	two, err := expected.Reopened()
	if err != nil {
		return err
	}
	a, err := one.Versions()
	if err != nil {
		return err
	}
	z, err := two.Versions()
	if err != nil {
		return err
	}
	b, m, err := one.Manifest()
	if err != nil {
		return err
	}
	b2, m2, err := two.Manifest()
	if err != nil {
		return err
	}
	if !slices.Equal(a, z) || b != b2 || !bytes.Equal(m, m2) {
		return ErrReference
	}
	return nil
}
