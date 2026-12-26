package nexttrust

import (
	"bytes"
	"context"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
	"github.com/enbu-net/enbu/pkg/signing"
)

// VerifiedCandidateStreamedIntent authenticates the exact locally
// signed original preparation and current staged observation. It is
// not a durable receipt, outbox, publication or authority pin.
type VerifiedCandidateStreamedIntent struct {
	wire     []byte
	reopened *CandidateReopenedStreamedEdits
}

func (p *VerifiedCandidateStreamedIntent) Wire() ([]byte, error) {
	if p == nil || p.reopened == nil || len(p.wire) == 0 {
		return nil, artifact.ErrInvalid
	}
	return bytes.Clone(p.wire), nil
}
func (p *VerifiedCandidateStreamedIntent) Reopened() (*CandidateReopenedStreamedEdits, error) {
	if p == nil || p.reopened == nil || len(p.wire) == 0 {
		return nil, artifact.ErrInvalid
	}
	return p.reopened, nil
}

// SignCandidateStreamedIntent accepts only freshly prepared
// author-origin context, never a detached re-open observation. Exact
// independent staged readback precedes one additional local signature.
func SignCandidateStreamedIntent(ctx context.Context, source *CandidateDeltaFixtureReader, in *CandidateScaleMemberWriterInput, p *CandidatePreparedStreamedEdits, spool candidateMaterialReadSpool, signer signing.Signer, b CandidateCreationBudget, oci CandidateOCIBudget, limit int) (*VerifiedCandidateStreamedIntent, error) {
	if source == nil || spool == nil || signer == nil || !candidateMemberPendingLimit(limit) {
		return nil, artifact.ErrInvalid
	}
	expected, err := candidateNewStreamedIntentContext(in)
	if err != nil {
		return nil, err
	}
	body, err := candidateNewStreamedIntentBody(p, expected)
	if err != nil {
		return nil, err
	}
	raw, err := artifact.EncodeBounded(body, limit)
	if err != nil {
		return nil, err
	}
	if _, err = artifact.EncodeBounded(&candidateMemberPendingFrame{Body: raw, Signature: make([]byte, candidateMemberPendingSignatureBytes)}, limit); err != nil {
		return nil, err
	}
	transcript, err := candidateMemberPendingTranscriptBytes(raw)
	if err != nil {
		return nil, err
	}
	staged := body.staged()
	staged.Versions = slices.Clone(p.versions)
	reopened, err := ReopenCandidateScaleMemberStreamedEdits(ctx, source, in, &staged, spool, b, oci)
	if err != nil {
		return nil, err
	}
	access := candidateStreamedIntentAccess(in)
	return secretmem.Run(func() (*VerifiedCandidateStreamedIntent, error) {
		scope, err := candidateOpenMemberPendingScope(ctx, source, &access, b.Fixture)
		if err != nil {
			return nil, err
		}
		defer scope.close()
		role := scope.roles[in.Device]
		if role == nil || !signer.Public().Equal(role.card.Key) {
			return nil, artifact.ErrAuthority
		}
		wire, err := candidateSignStreamedIntentWire(ctx, signer, role.card, raw, transcript, limit)
		if err != nil {
			return nil, err
		}

		return &VerifiedCandidateStreamedIntent{wire: wire, reopened: reopened}, nil
	})
}

func candidateSignStreamedIntentWire(ctx context.Context, signer signing.Signer, card *nextwire.DeviceCard, raw, transcript []byte, limit int) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	sig, err := signer.Sign(candidateStreamedIntentDomain, transcript)
	if err != nil {
		return nil, err
	}
	if len(sig) != candidateMemberPendingSignatureBytes {
		return nil, artifact.ErrInvalid
	}
	if err = signing.Verify(card.Key, candidateStreamedIntentDomain, transcript, sig); err != nil {
		return nil, err
	}
	wire, err := artifact.EncodeBounded(&candidateMemberPendingFrame{Body: raw, Signature: sig}, limit)
	if err != nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	return wire, nil
}

func candidateStreamedIntentAccess(in *CandidateScaleMemberWriterInput) CandidateScaleMemberPublicationAccess {
	return CandidateScaleMemberPublicationAccess{Genesis: in.Genesis, Root: in.Root, Grant: in.Grant, Witness: in.Witness, Expected: in.Expected, Device: in.Device, Identity: in.Identity}
}
func candidateDecodeStreamedIntent(wire []byte, limit int) (*candidateMemberPendingFrame, *candidateStreamedIntentBody, error) {
	if !candidateMemberPendingLimit(limit) || len(wire) == 0 || len(wire) > limit {
		return nil, nil, artifact.ErrInvalid
	}
	var frame candidateMemberPendingFrame
	if err := artifact.DecodeBounded(wire, &frame, limit); err != nil {
		return nil, nil, err
	}
	if len(frame.Body) == 0 || len(frame.Signature) != candidateMemberPendingSignatureBytes {
		return nil, nil, artifact.ErrInvalid
	}
	var body candidateStreamedIntentBody
	if err := artifact.DecodeBounded(frame.Body, &body, limit); err != nil {
		return nil, nil, err
	}
	if err := candidateCheckStreamedIntentBody(&body); err != nil {
		return nil, nil, err
	}
	return &frame, &body, nil
}

// RecoverCandidateStreamedIntent has no signer and does not accept
// caller-selected overrides. The original selection comes only from
// the independently verified canonical local intent signature.
func RecoverCandidateStreamedIntent(ctx context.Context, source *CandidateDeltaFixtureReader, in *CandidateScaleMemberWriterInput, wire []byte, spool candidateMaterialReadSpool, b CandidateCreationBudget, oci CandidateOCIBudget, limit int) (*VerifiedCandidateStreamedIntent, error) {
	if spool == nil {
		return nil, artifact.ErrInvalid
	}
	return candidateRecoverStreamedIntent(ctx, source, in, wire, func(context.Context, *candidateStagedPrefix) (candidateMaterialReadSpool, error) { return spool, nil }, b, oci, limit)
}

// Internal resolver is only invoked after verified signed intent and
// accepted prior replay. Local recovery supplies its existing read-only
// staged Pack source; remote completion supplies an independent actual
// manifest/prefix/Material read operation. No caller can inject a proof.
type candidateStreamedRecoverySource func(context.Context, *candidateStagedPrefix) (candidateMaterialReadSpool, error)

func (r candidateStreamedRecoverySource) open(ctx context.Context, p *candidateStagedPrefix) (candidateMaterialReadSpool, error) {
	spool, err := r(ctx, p)
	if err != nil {
		return nil, err
	}
	if spool == nil {
		return nil, artifact.ErrInvalid
	}
	return spool, nil
}

func candidateRecoverStreamedIntent(ctx context.Context, source *CandidateDeltaFixtureReader, in *CandidateScaleMemberWriterInput, wire []byte, resolve candidateStreamedRecoverySource, b CandidateCreationBudget, oci CandidateOCIBudget, limit int) (*VerifiedCandidateStreamedIntent, error) {
	if source == nil || resolve == nil || !candidateMemberPendingLimit(limit) || len(wire) == 0 || len(wire) > limit {
		return nil, artifact.ErrInvalid
	}
	// Input bytes must remain exact across untrusted read callbacks.
	wire = bytes.Clone(wire)
	if err := in.checkPosition(); err != nil {
		return nil, err
	}
	if len(in.Edits) != 0 || len(in.Selected) != 0 {
		return nil, artifact.ErrInvalid
	}
	frame, body, err := candidateDecodeStreamedIntent(wire, limit)
	if err != nil {
		return nil, err
	}
	bound, err := candidateStreamedRecoveryBinding(in, body, b)
	if err != nil {
		return nil, err
	}
	transcript, err := candidateMemberPendingTranscriptBytes(frame.Body)
	if err != nil {
		return nil, err
	}
	access := candidateStreamedIntentAccess(bound)
	return secretmem.Run(func() (*VerifiedCandidateStreamedIntent, error) {
		reader, scope, err := candidateOpenMemberPendingReader(ctx, source, &access, b.Fixture)
		if err != nil {
			return nil, err
		}
		defer scope.close()
		if err = signing.Verify(scope.roles[bound.Device].card.Key, candidateStreamedIntentDomain, transcript, frame.Signature); err != nil {
			return nil, err
		}
		staged := body.staged()
		detached, err := candidateCheckedStagedPrefixCore(&staged, &bound.Expected, b, oci)
		if err != nil {
			return nil, err
		}
		detached.expectedVersionDigest = &body.VersionsDigest
		current, err := candidateOpenMemberWriterReplay(ctx, reader, scope, &bound.Witness.snapshot, bound.Selected, b.Fixture)
		if err != nil {
			return nil, err
		}
		defer current.close()
		spool, err := resolve.open(ctx, detached)
		if err != nil {
			return nil, err
		}
		reopened, err := candidateReopenStreamedEdits(ctx, reader, scope, current, detached, spool, b, oci)
		if err != nil {
			return nil, err
		}
		return &VerifiedCandidateStreamedIntent{wire: wire, reopened: reopened}, nil
	})
}

func candidateStreamedRecoveryBinding(in *CandidateScaleMemberWriterInput, body *candidateStreamedIntentBody, b CandidateCreationBudget) (*CandidateScaleMemberWriterInput, error) {
	if b.MaxMaterialBytes < 0 || b.MaxChunks < 0 || b.MaxChunks > 4096 || b.MaxPlanBytes <= 0 || len(body.Context.Selected) >= b.Fixture.Replay.MaxCommits {
		return nil, nextwire.ErrPayloadBudget
	}
	bound := *in
	bound.Selected = make([]CandidateFixtureLocator, len(body.Context.Selected))
	for i := range body.Context.Selected {
		bound.Selected[i] = body.Context.Selected[i].locator()
	}
	expected, err := candidateNewStreamedIntentContext(&bound)
	if err != nil {
		return nil, err
	}
	if !body.Context.equal(expected) {
		return nil, ErrCandidatePinIdentity
	}
	return &bound, nil
}

// CandidateStreamedMaterialDescriptor exposes only a verified immutable
// ciphertext object's exact SHA256 identity and wire size; no DEK,
// plaintext or material ordering. It is not later availability proof.
type CandidateStreamedMaterialDescriptor struct {
	Object    nextwire.ObjectID
	WireBytes uint64
}

func (p *VerifiedCandidateStreamedIntent) MaterialDescriptors() ([]CandidateStreamedMaterialDescriptor, error) {
	if p == nil || p.reopened == nil || p.reopened.checked == nil || p.reopened.checked.root == nil || len(p.wire) == 0 {
		return nil, artifact.ErrInvalid
	}
	root := p.reopened.checked.root
	if len(root.inventory) < 2 {
		return nil, artifact.ErrInvalid
	}
	out := make([]CandidateStreamedMaterialDescriptor, 0, len(root.inventory)-2)
	for _, d := range root.inventory[2:] {
		out = append(out, CandidateStreamedMaterialDescriptor{Object: d.Object, WireBytes: d.Bytes})
	}
	return out, nil
}
