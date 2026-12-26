package nextfixtureoci

import (
	"bytes"
	"context"
	"errors"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/opencontainers/go-digest"
	"oras.land/oras-go/v2/errdef"
)

type LocalMemberPublicationState uint8

const (
	LocalMemberPublished LocalMemberPublicationState = iota + 1
	LocalMemberAlreadyPublished
	LocalMemberPublicationUnknown
)

type LocalMemberPublicationResult struct {
	State   LocalMemberPublicationState
	Locator nexttrust.CandidateFixtureLocator
}

var ErrLocalMemberPublicationUnknown = errors.New("exact member publication outcome not independently established")

// LocalScaleMemberPublisher is separate from all authority pin/issuance
// stores. It accepts only the existing literal-loopback OCI transport.
// No discovery, tags, deletion, or durable outbox.
type LocalScaleMemberPublisher struct {
	publisher *LocalFixturePublisher
	read      nexttrust.CandidateOCITransport
	budget    LocalFixturePublicationBudget
}

func NewLocalScaleMemberPublisher(host, control, data string, b LocalFixturePublicationBudget) (*LocalScaleMemberPublisher, error) {
	p, err := NewLocalFixturePublisher(host, control, data)
	if err != nil {
		return nil, err
	}
	r, err := NewLocalReadTransport(host, control, data)
	if err != nil {
		return nil, err
	}
	if b.Roots.MaxRoots < 1 || b.Roots.MaxManifestBytes <= 0 || b.Roots.MaxObjectsPerRoot <= 0 || b.MaxBlobBytes <= 0 || b.Mode != CheckEveryReferencedBlob && b.Mode != ReuseUploadedBlobInOperation {
		return nil, artifact.ErrInvalid
	}
	return &LocalScaleMemberPublisher{publisher: p, read: r, budget: b}, nil
}

// Publish rechecks actual accepted scope/role/bases and all prepared
// ciphertext before writing. If the exact immutable manifest already
// exists it must independently verify the whole Commit and material;
// no repeated PUT. Otherwise only exact not-found permits one local
// publish. Unknown responses or invalid existing bytes never count
// as success or allow a speculative new/different root.
func (p *LocalScaleMemberPublisher) Publish(ctx context.Context, a *nexttrust.CandidateScaleMemberPublicationAccess, prepared *nexttrust.PreparedScaleMemberPublication, bindings []nexttrust.CandidateOCIRootBinding, routes []nexttrust.CandidateDeltaControlBinding, maxRoutes int, b nexttrust.CandidateCreationBudget) (*LocalMemberPublicationResult, error) {
	if p == nil || a == nil || prepared == nil {
		return nil, artifact.ErrInvalid
	}
	if err := nexttrust.CheckCandidateScaleRouteBudget(routes, nil, maxRoutes, p.budget.Roots.MaxRoots); err != nil {
		return nil, err
	}
	bundle, loc, err := prepared.PublicationBundle()
	if err != nil {
		return nil, err
	}
	root, err := nexttrust.EncodeCandidateOCIFixtureRoot(&bundle, &loc, p.budget.Roots)
	if err != nil {
		return nil, err
	}
	if err = p.checkRootBudget(root); err != nil {
		return nil, err
	}
	base, all, err := p.memberReaders(bindings, routes, maxRoutes, &root.Binding)
	if err != nil {
		return nil, err
	}
	if err = nexttrust.CheckPreparedScaleMemberPublication(ctx, base, a, prepared, b); err != nil {
		return nil, err
	}
	// Probe only the exact actual OCI manifest ID. A general reader
	// "not found" might be a prerequisite or blob, never permission
	// to publish before the verified prepared-intent guard.
	d, raw, err := p.read.ReadManifest(ctx, loc.Placement, root.Binding.Manifest, p.budget.Roots.MaxManifestBytes)
	if err == nil {
		if d.Digest != root.Manifest.Digest || d.Size != root.Manifest.Size || digest.FromBytes(raw) != d.Digest || !bytes.Equal(raw, root.ManifestBytes) {
			return memberPublicationUnknown(&loc, nexttrust.ErrReference)
		}
		if err = nexttrust.VerifyPublishedScaleMemberPublication(ctx, all, a, prepared, b); err != nil {
			return memberPublicationUnknown(&loc, err)
		}
		return &LocalMemberPublicationResult{State: LocalMemberAlreadyPublished, Locator: loc}, nil
	}
	if !errors.Is(err, errdef.ErrNotFound) {
		return memberPublicationUnknown(&loc, err)
	}
	out, err := p.publisher.Publish(ctx, []nexttrust.CandidateFixtureBundle{bundle}, []nexttrust.CandidateFixtureLocator{loc}, &p.budget)
	if err != nil {
		return memberPublicationUnknown(&loc, err)
	}
	if out == nil || len(out.Bindings) != 1 || out.Bindings[0] != root.Binding {
		return memberPublicationUnknown(&loc, nexttrust.ErrReference)
	}
	if err = nexttrust.VerifyPublishedScaleMemberPublication(ctx, all, a, prepared, b); err != nil {
		return memberPublicationUnknown(&loc, err)
	}
	return &LocalMemberPublicationResult{State: LocalMemberPublished, Locator: loc}, nil
}

func memberPublicationUnknown(loc *nexttrust.CandidateFixtureLocator, err error) (*LocalMemberPublicationResult, error) {
	return &LocalMemberPublicationResult{State: LocalMemberPublicationUnknown, Locator: *loc}, errors.Join(ErrLocalMemberPublicationUnknown, err)
}
func (p *LocalScaleMemberPublisher) checkRootBudget(root *nexttrust.CandidateOCIFixtureEncodedRoot) error {
	left := p.budget.MaxPublishedBytes
	if uint64(len(root.ManifestBytes)) > left {
		return nextwire.ErrPayloadBudget
	}
	left -= uint64(len(root.ManifestBytes))
	for i := range root.Blobs {
		n := root.Blobs[i].Descriptor.Size
		if n <= 0 || n > int64(p.budget.MaxBlobBytes) || uint64(n) > left {
			return nextwire.ErrPayloadBudget
		}
		left -= uint64(n)
	}
	return nil
}
func (p *LocalScaleMemberPublisher) memberReaders(bindings []nexttrust.CandidateOCIRootBinding, routes []nexttrust.CandidateDeltaControlBinding, maxRoutes int, expected *nexttrust.CandidateOCIRootBinding) (*nexttrust.CandidateDeltaFixtureReader, *nexttrust.CandidateDeltaFixtureReader, error) {
	if len(bindings) > p.budget.Roots.MaxRoots {
		return nil, nil, nextwire.ErrPayloadBudget
	}
	base := make([]nexttrust.CandidateOCIRootBinding, 0, len(bindings))
	found := false
	for i := range bindings {
		v := &bindings[i]
		if v.Locator.Root != expected.Locator.Root {
			base = append(base, *v)
			continue
		}
		if found || *v != *expected {
			return nil, nil, nexttrust.ErrReference
		}
		found = true
	}
	all := append(slices.Clone(base), *expected)
	read := func(b []nexttrust.CandidateOCIRootBinding) (*nexttrust.CandidateDeltaFixtureReader, error) {
		o, err := nexttrust.NewCandidateFixtureOCIReader(p.read, b, p.budget.Roots)
		if err != nil {
			return nil, err
		}
		return nexttrust.NewCandidateDeltaFixtureReader(o, routes, maxRoutes)
	}
	one, err := read(base)
	if err != nil {
		return nil, nil, err
	}
	two, err := read(all)
	if err != nil {
		return nil, nil, err
	}
	return one, two, nil
}
