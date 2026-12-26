package nextfixtureoci

import (
	"bytes"
	"context"
	"errors"
	"math"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"oras.land/oras-go/v2/errdef"
)

// StreamedMemberPublicationStage is only an untrusted read capability.
// The actual rooted store supplies it under its active session lock.
// Authenticity and exact scope always come from independent verification,
// never from the interface or a claim that its bytes are persisted.
type StreamedMemberPublicationStage interface {
	ReadIntent(ctx context.Context) ([]byte, error)
	ReadMaterial(ctx context.Context, object nextwire.ObjectID, limit int) ([]byte, error)
}

func (p *LocalScaleMemberPublisher) streamedPrior(bindings []nexttrust.CandidateOCIRootBinding, routes []nexttrust.CandidateDeltaControlBinding, maxRoutes int) (*nexttrust.CandidateDeltaFixtureReader, error) {
	if len(bindings) >= p.budget.Roots.MaxRoots {
		return nil, nextwire.ErrPayloadBudget
	}
	if err := nexttrust.CheckCandidateScaleRouteBudget(routes, nil, maxRoutes, p.budget.Roots.MaxRoots); err != nil {
		return nil, err
	}
	reader, err := nexttrust.NewCandidateFixtureOCIReader(p.read, bindings, p.budget.Roots)
	if err != nil {
		return nil, err
	}
	return nexttrust.NewCandidateDeltaFixtureReader(reader, routes, maxRoutes)
}

// PublishStreamed recovers the exact signed original intent and all
// material before any write, then publishes one immutable physical root
// with only one bounded Material Pack and its snapshot per upload. No new signer,
// default provider, authority pin, service or cleanup.
func (p *LocalScaleMemberPublisher) PublishStreamed(ctx context.Context, in *nexttrust.CandidateScaleMemberWriterInput, stage StreamedMemberPublicationStage, bindings []nexttrust.CandidateOCIRootBinding, routes []nexttrust.CandidateDeltaControlBinding, maxRoutes int, b nexttrust.CandidateCreationBudget, intentLimit int) (*LocalMemberPublicationResult, error) {
	if p == nil || in == nil || stage == nil || intentLimit <= 0 || intentLimit > nexttrust.MaxCandidateMemberPendingBytes {
		return nil, artifact.ErrInvalid
	}
	prior, err := p.streamedPrior(bindings, routes, maxRoutes)
	if err != nil {
		return nil, err
	}
	wire, err := stage.ReadIntent(ctx)
	if err != nil {
		return nil, err
	}
	if len(wire) == 0 || len(wire) > intentLimit {
		return nil, nextwire.ErrPayloadBudget
	}
	wire = bytes.Clone(wire)
	recovered, err := nexttrust.RecoverCandidateStreamedIntent(ctx, prior, in, wire, stage, b, p.budget.Roots, intentLimit)
	if err != nil {
		return nil, err
	}
	shape, err := recovered.PublicationShape()
	if err != nil {
		return nil, err
	}
	for i := range bindings {
		if bindings[i].Locator.Root == shape.Binding.Locator.Root {
			// This prospective root must not reside in independent
			// prior proof routes, even with an exact physical binding.
			return nil, nexttrust.ErrReference
		}
	}
	if err = p.checkStreamedRootBudget(shape); err != nil {
		return nil, err
	}
	// Stable stage holds exact original pending bytes. Even a
	// noncooperative change observed before publication is refused.
	if err = checkStreamedPending(ctx, stage, wire); err != nil {
		return nil, err
	}
	return p.publishStreamedChecked(ctx, prior, in, stage, wire, recovered, shape, b, intentLimit)
}

func checkStreamedPending(ctx context.Context, stage StreamedMemberPublicationStage, wire []byte) error {
	actual, err := stage.ReadIntent(ctx)
	if err != nil {
		return err
	}
	if !bytes.Equal(actual, wire) {
		return nexttrust.ErrReference
	}
	return nil
}

func (p *LocalScaleMemberPublisher) publishStreamedChecked(ctx context.Context, prior *nexttrust.CandidateDeltaFixtureReader, in *nexttrust.CandidateScaleMemberWriterInput, stage StreamedMemberPublicationStage, wire []byte, recovered *nexttrust.VerifiedCandidateStreamedIntent, shape *nexttrust.CandidateStreamedPublicationShape, b nexttrust.CandidateCreationBudget, limit int) (*LocalMemberPublicationResult, error) {
	loc := shape.Binding.Locator
	state := LocalMemberAlreadyPublished
	d, raw, err := p.read.ReadManifest(ctx, loc.Placement, shape.Binding.Manifest, p.budget.Roots.MaxManifestBytes)
	switch {
	case err == nil:
		if d.Digest != shape.Manifest.Digest || d.Size != shape.Manifest.Size || d.MediaType != shape.Manifest.MediaType || digest.FromBytes(raw) != d.Digest || !bytes.Equal(raw, shape.ManifestBytes) {
			return memberPublicationUnknown(&loc, nexttrust.ErrReference)
		}
	case errors.Is(err, errdef.ErrNotFound):
		if err = p.writeStreamedRoot(ctx, stage, wire, shape); err != nil {
			return memberPublicationUnknown(&loc, err)
		}
		state = LocalMemberPublished
	default:
		return memberPublicationUnknown(&loc, err)
	}
	// This is a fresh remote-only read-back of actual exact prefix,
	// manifest/config and all touched Material; no local spool fallback.
	if err = nexttrust.VerifyPublishedCandidateStreamedIntent(ctx, p.read, prior, in, recovered, b, p.budget.Roots, limit); err != nil {
		return memberPublicationUnknown(&loc, err)
	}
	if err = checkStreamedPending(ctx, stage, wire); err != nil {
		return memberPublicationUnknown(&loc, err)
	}
	return &LocalMemberPublicationResult{State: state, Locator: loc}, nil
}

func (p *LocalScaleMemberPublisher) checkStreamedRootBudget(shape *nexttrust.CandidateStreamedPublicationShape) error {
	if shape == nil || len(shape.Prefix) != 3 || len(shape.Materials)+2 > p.budget.Roots.MaxObjectsPerRoot || len(shape.ManifestBytes) > p.budget.Roots.MaxManifestBytes || len(shape.ManifestBytes) == 0 || int64(len(shape.ManifestBytes)) != shape.Manifest.Size || digest.FromBytes(shape.ManifestBytes) != shape.Manifest.Digest {
		return nextwire.ErrPayloadBudget
	}
	left := p.budget.MaxPublishedBytes
	if uint64(len(shape.ManifestBytes)) > left {
		return nextwire.ErrPayloadBudget
	}
	left -= uint64(len(shape.ManifestBytes))
	seen := make(map[digest.Digest]bool, len(shape.Prefix)+len(shape.Materials))
	add := func(d *ocispec.Descriptor) error {
		if d.Size <= 0 || d.Size > int64(p.budget.MaxBlobBytes) || uint64(d.Size) > left {
			return nextwire.ErrPayloadBudget
		}
		if !validSHA256(d.Digest.String()) || seen[d.Digest] {
			return nexttrust.ErrReference
		}
		seen[d.Digest] = true
		left -= uint64(d.Size)
		return nil
	}
	for i := range shape.Prefix {
		blob := &shape.Prefix[i]
		if int64(len(blob.Bytes)) != blob.Descriptor.Size || digest.FromBytes(blob.Bytes) != blob.Descriptor.Digest {
			return nexttrust.ErrReference
		}
		if err := add(&blob.Descriptor); err != nil {
			return err
		}
	}
	for i := range shape.Materials {
		if err := add(&shape.Materials[i].Descriptor); err != nil {
			return err
		}
	}
	return nil
}

func (p *LocalScaleMemberPublisher) writeStreamedRoot(ctx context.Context, stage StreamedMemberPublicationStage, wire []byte, shape *nexttrust.CandidateStreamedPublicationShape) error {
	loc := shape.Binding.Locator
	repo := p.publisher.repos[loc.Placement]
	if repo == nil {
		return artifact.ErrInvalid
	}
	op := &localPublication{publisher: p.publisher, budget: p.budget, uploaded: make(map[publicationBlobKey]int64)}
	for i := range shape.Prefix {
		if err := op.publishBlob(ctx, repo, loc.Placement, &shape.Prefix[i]); err != nil {
			return err
		}
	}
	for i := range shape.Materials {
		if err := p.writeStreamedPack(ctx, op, stage, shape, i); err != nil {
			return err
		}
	}
	if err := checkStreamedPending(ctx, stage, wire); err != nil {
		return err
	}
	if err := op.consume(uint64(len(shape.ManifestBytes))); err != nil {
		return err
	}
	return repo.Manifests().Push(ctx, shape.Manifest, bytes.NewReader(shape.ManifestBytes))
}

func (p *LocalScaleMemberPublisher) writeStreamedPack(ctx context.Context, op *localPublication, stage StreamedMemberPublicationStage, shape *nexttrust.CandidateStreamedPublicationShape, i int) error {
	d := &shape.Materials[i]
	if d.Descriptor.Size <= 0 || d.Descriptor.Size > int64(p.budget.MaxBlobBytes) || d.Descriptor.Size > math.MaxInt {
		return nextwire.ErrPayloadBudget
	}
	raw, err := stage.ReadMaterial(ctx, d.Object, int(d.Descriptor.Size))
	if err != nil {
		return err
	}
	if int64(len(raw)) != d.Descriptor.Size {
		return nexttrust.ErrReference
	}
	blob := &nexttrust.CandidateOCIFixtureBlob{Descriptor: d.Descriptor, Bytes: bytes.Clone(raw)}
	loc := shape.Binding.Locator
	// Existing publication primitive validates exact bytes/digest before
	// HEAD/POST/PUT. Each call holds one actual bounded Pack only.
	return op.publishBlob(ctx, p.publisher.repos[loc.Placement], loc.Placement, blob)
}
