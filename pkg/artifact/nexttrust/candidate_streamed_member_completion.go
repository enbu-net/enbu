package nexttrust

import (
	"bytes"
	"context"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
)

// VerifiedCandidateStreamedCompletion is an opaque observation derived
// only from a fresh remote-only authenticated signed-intent recovery.
// It is not a durable authority receipt, future availability/retention,
// global newest or a filesystem-deletion authorization. This slice has
// no cleanup caller.
type VerifiedCandidateStreamedCompletion struct {
	wire      []byte
	binding   CandidateOCIRootBinding
	materials []CandidateStreamedMaterialDescriptor
}

func (p *VerifiedCandidateStreamedCompletion) valid() bool {
	return p != nil && len(p.wire) > 0 && p.binding.Manifest != (CandidateOCIManifestID{}) && candidateScaleReceiptLocator(&p.binding.Locator, p.binding.Locator.Owner, CandidateFixtureCommitRoot) && p.materials != nil
}

func (p *VerifiedCandidateStreamedCompletion) MatchesIntent(wire []byte) bool {
	return p.valid() && bytes.Equal(p.wire, wire)
}

func (p *VerifiedCandidateStreamedCompletion) Binding() (CandidateOCIRootBinding, error) {
	if !p.valid() {
		return CandidateOCIRootBinding{}, artifact.ErrInvalid
	}
	return p.binding, nil
}

func (p *VerifiedCandidateStreamedCompletion) MaterialDescriptors() ([]CandidateStreamedMaterialDescriptor, error) {
	if !p.valid() {
		return nil, artifact.ErrInvalid
	}
	return slices.Clone(p.materials), nil
}

// RecoverPublishedCandidateStreamedCompletion accepts no local Pack
// source or signer. The prospective remote read is chosen only by the
// actual independently verified original signed compact intent, against
// the explicit fresh accepted prior context. Actual immutable manifest,
// config, signed/encrypted prefix and complete Material are rechecked.
// Existing pending and service behavior are unchanged.
func RecoverPublishedCandidateStreamedCompletion(ctx context.Context, transport CandidateOCITransport, prior *CandidateDeltaFixtureReader, in *CandidateScaleMemberWriterInput, wire []byte, b CandidateCreationBudget, oci CandidateOCIBudget, limit int) (*VerifiedCandidateStreamedCompletion, error) {
	if transport == nil {
		return nil, artifact.ErrInvalid
	}
	resolve := func(ctx context.Context, p *candidateStagedPrefix) (candidateMaterialReadSpool, error) {
		return candidateResolvePublishedStreamedCompletion(ctx, transport, p, b, oci)
	}
	actual, err := candidateRecoverStreamedIntent(ctx, prior, in, wire, resolve, b, oci, limit)
	if err != nil {
		return nil, err
	}
	materials, err := actual.MaterialDescriptors()
	if err != nil {
		return nil, err
	}
	encoding := actual.reopened.checked.root.encoding
	if encoding == nil {
		return nil, artifact.ErrInvalid
	}
	// Transfer private verified wire and descriptor identities only.
	// Do not clone signed/encrypted prefix or material/manifest bytes
	// into this read-only completion observation.
	return &VerifiedCandidateStreamedCompletion{wire: actual.wire, binding: encoding.binding, materials: materials}, nil
}

// No prospective remote requests before the internal resolver is
// reached after signed context, signature, canonical prefix and actual
// selected prior replay verification. Resolve even delete-only roots.
func candidateResolvePublishedStreamedCompletion(ctx context.Context, transport CandidateOCITransport, p *candidateStagedPrefix, b CandidateCreationBudget, oci CandidateOCIBudget) (candidateMaterialReadSpool, error) {
	if p == nil || len(p.prefix) != 2 {
		return nil, artifact.ErrInvalid
	}
	layers, err := candidateStreamedOCILayers(p.prefix)
	if err != nil {
		return nil, err
	}
	in := &p.input
	expected := &CandidateStreamedPublicationShape{
		Binding:       in.Binding,
		Manifest:      ocispec.Descriptor{MediaType: ocispec.MediaTypeImageManifest, Digest: digest.FromBytes(in.Manifest), Size: int64(len(in.Manifest))},
		ManifestBytes: in.Manifest,
		Prefix: []CandidateOCIFixtureBlob{
			{Descriptor: candidateFixtureOCIConfig(), Bytes: []byte("{}")},
			{Descriptor: layers[0], Bytes: in.Record},
			{Descriptor: layers[1], Bytes: in.Changes},
		},
	}
	remote, err := candidatePublishedStreamedReader(ctx, transport, expected, oci)
	if err != nil {
		return nil, err
	}
	if err = candidateVerifyPublishedStreamedPrefix(ctx, transport, remote, expected, b); err != nil {
		return nil, err
	}
	return remote, nil
}
