package nexttrust

import (
	"context"
	"crypto/rand"
	"errors"
	"slices"

	agefile "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/internal/nextcandidate"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
	"github.com/enbu-net/enbu/pkg/signing"
)

type CandidateMemberEditKind uint8

const (
	CandidateMemberCreate CandidateMemberEditKind = iota + 1
	CandidateMemberReplace
	CandidateMemberDelete
)

type CandidateMemberEdit struct {
	Kind     CandidateMemberEditKind
	Artifact nextwire.ArtifactID
	Observed []nextwire.VersionID
	Value    *CandidateCreationInput
}
type CandidateMemberWriterInput struct {
	Initial  CandidateFixtureInput // public description: no Authority private identity
	Receipt  *CandidatePinReceipt  // actual accepted bounded generic membership only
	Expected CandidatePinValue     // actual accepted exact position, not newest discovery
	Device   nextwire.DeviceID
	Identity *agefile.HybridIdentity
	Selected []CandidateFixtureLocator // explicit actual current direct roots
	Edits    []CandidateMemberEdit
}
type CandidateMemberCommitPlan struct {
	Commit   nextwire.RecordRef
	Versions []nextwire.VersionID // exact signed order including tombstones
	Locator  CandidateFixtureLocator
	Bundle   CandidateFixtureBundle
}

var ErrCandidateMemberWriterBase = errors.New("candidate member writer requires the exact single current live observed base")

// PrepareCandidateMemberCommit is a bounded isolated actual recipient
// writer author. It produces one encrypted signed direct Commit plan,
// never provider publication, a pin, or a latest-state claim.
func PrepareCandidateMemberCommit(ctx context.Context, source *CandidateFixtureOCIReader, in *CandidateMemberWriterInput, signer signing.Signer, b CandidateCreationBudget) (*CandidateMemberCommitPlan, error) {
	if source == nil || signer == nil {
		return nil, artifact.ErrInvalid
	}
	if err := candidateMemberWriterInput(in, b); err != nil {
		return nil, err
	}
	return secretmem.Run(func() (*CandidateMemberCommitPlan, error) {
		reader, err := source.candidateOperation()
		if err != nil {
			return nil, err
		}
		scope, err := candidateOpenMemberWriterScope(ctx, reader, in, b.Fixture)
		if err != nil {
			return nil, err
		}
		defer scope.close()
		return candidateAuthorMemberCurrent(ctx, reader, scope, &in.Receipt.cut.Snapshot, in.Selected, in.Edits, signer, b)
	})
}

func candidateAuthorMemberCurrent(ctx context.Context, reader candidateObjectReader, scope *candidateAuthenticatedScope, snapshot *CandidateFixtureLocator, selected []CandidateFixtureLocator, edits []CandidateMemberEdit, signer signing.Signer, b CandidateCreationBudget) (*CandidateMemberCommitPlan, error) {
	role := scope.roles[scope.trust.device]
	if role == nil || !slices.Contains(role.person.Rights, nextwire.WriteRight) || !signer.Public().Equal(role.card.Key) {
		return nil, artifact.ErrAuthority
	}
	current, err := candidateOpenMemberWriterReplay(ctx, reader, scope, snapshot, selected, b.Fixture)
	if err != nil {
		return nil, err
	}
	defer current.close()
	if err = candidateMemberWriterReplayAllowance(current.core, edits); err != nil {
		return nil, err
	}
	if err = candidateCheckMemberWriterBases(ctx, reader, scope, current, edits, b.Fixture.Material); err != nil {
		return nil, err
	}
	return candidateAuthorMemberEdits(ctx, scope, role.card, current.core, edits, signer, b)
}

func candidateMemberWriterInput(in *CandidateMemberWriterInput, b CandidateCreationBudget) error {
	if in == nil || !in.Receipt.valid() || in.Receipt.membership == nil || in.Initial.Identity != nil || in.Initial.PathMode != CandidateFixtureDirectPath || in.Identity == nil || in.Device == (nextwire.DeviceID{}) || in.Device == in.Receipt.value.Device || len(in.Initial.Commits) != 0 || in.Initial.Cut != nil || len(in.Initial.MaterialReads) != 0 {
		return artifact.ErrInvalid
	}
	if in.Expected != in.Receipt.value {
		return ErrCandidatePinIdentity
	}
	if in.Receipt.membership.rekey.pending() {
		return ErrHandoverUnsupported
	}
	return candidateMemberPlanInput(in.Selected, in.Edits, b)
}
func candidateMemberPlanInput(selected []CandidateFixtureLocator, edits []CandidateMemberEdit, b CandidateCreationBudget) error {
	if len(selected) >= b.Fixture.Replay.MaxCommits || len(selected) > 4096 || len(edits) > b.Fixture.Replay.MaxVersions || len(edits) > b.Fixture.Payload.MaxItems || len(edits) > 4096 || b.MaxMaterialBytes < 0 || b.MaxChunks < 0 || b.MaxChunks > 4096 || b.MaxPlanBytes <= 0 {
		return nextwire.ErrPayloadBudget
	}
	if len(edits) == 0 {
		return artifact.ErrInvalid
	}
	if err := candidateMemberSelectedRoots(selected); err != nil {
		return err
	}
	return candidateMemberEditInput(edits, b)
}

func candidateMemberSelectedRoots(selected []CandidateFixtureLocator) error {
	seen := make(map[nextwire.StatementID]bool, len(selected))
	for i := range selected {
		loc := &selected[i]
		if loc.Owner.Statement == (nextwire.StatementID{}) || loc.Owner.Object == (nextwire.ObjectID{}) || !candidateScaleReceiptLocator(loc, loc.Owner, CandidateFixtureCommitRoot) || seen[loc.Owner.Statement] {
			return ErrReference
		}
		seen[loc.Owner.Statement] = true
	}
	return nil
}
func candidateMemberEditInput(edits []CandidateMemberEdit, b CandidateCreationBudget) error {
	seen := make(map[nextwire.ArtifactID]bool, len(edits))
	remaining, chunks, plan := b.MaxMaterialBytes, b.MaxChunks, b.MaxPlanBytes
	for i := range edits {
		e := &edits[i]
		if err := candidateMemberEditShape(e, seen); err != nil {
			return err
		}
		if e.Value == nil {
			continue
		}
		v := e.Value
		if v.Metadata.Merge != nextwire.MergeOpaque {
			return ErrHandoverUnsupported
		}
		if len(v.Data) > remaining || len(v.Data) > plan || len(v.Metadata.Tags) > b.Fixture.Payload.MaxItems || len(v.Metadata.Annotations) > b.Fixture.Payload.MaxItems {
			return nextwire.ErrPayloadBudget
		}
		remaining -= len(v.Data)
		plan -= len(v.Data)
		if v.Blob {
			if len(v.Data) == 0 {
				return artifact.ErrInvalid
			}
			n := 1 + (len(v.Data)-1)/int(nextwire.MaterialChunkBytes)
			if n > chunks {
				return nextwire.ErrPayloadBudget
			}
			chunks -= n
		}
	}
	return nil
}
func candidateMemberEditShape(e *CandidateMemberEdit, seen map[nextwire.ArtifactID]bool) error {
	return candidateMemberEditFields(e.Kind, e.Artifact, e.Observed, e.Value != nil, seen)
}

func candidateMemberEditFields(kind CandidateMemberEditKind, id nextwire.ArtifactID, observed []nextwire.VersionID, hasValue bool, seen map[nextwire.ArtifactID]bool) error {
	switch kind {
	case CandidateMemberCreate:
		if id != (nextwire.ArtifactID{}) || len(observed) != 0 || !hasValue {
			return artifact.ErrInvalid
		}
	case CandidateMemberReplace, CandidateMemberDelete:
		if id == (nextwire.ArtifactID{}) || len(observed) != 1 || observed[0].Artifact != id || observed[0].Commit == (nextwire.StatementID{}) || seen[id] || (kind == CandidateMemberDelete) != (!hasValue) {
			return artifact.ErrInvalid
		}
		seen[id] = true
	default:
		return artifact.ErrInvalid
	}
	return nil
}

func candidateOpenMemberWriterScope(ctx context.Context, reader candidateObjectReader, in *CandidateMemberWriterInput, b CandidateFixtureBudget) (*candidateAuthenticatedScope, error) {
	t, err := checkCandidatePublicInitialTrust(ctx, reader, &in.Initial, b)
	if err != nil {
		return nil, err
	}
	if err = candidateGenesisSingleOwner(ctx, reader, t, &in.Initial.Root, b); err != nil {
		return nil, err
	}
	member := &CandidateMembershipRecipientInput{Initial: in.Initial, Receipt: in.Receipt, Device: in.Device, Identity: in.Identity}
	return candidateOpenVerifiedMembershipRecipientScope(ctx, reader, t, member, b)
}

func candidateAuthorMemberEdits(ctx context.Context, scope *candidateAuthenticatedScope, card *nextwire.DeviceCard, core *replayCoreResult, requested []CandidateMemberEdit, signer signing.Signer, b CandidateCreationBudget) (*CandidateMemberCommitPlan, error) {
	edits := make([]nextwire.Edit, 0, len(requested))
	defer func() { candidateClearMemberEdits(edits) }()
	chunks := make([][]byte, 0)
	ids := make(map[nextwire.ArtifactID]bool, len(core.live)+len(requested))
	for i := range core.live {
		ids[core.live[i].Version.Artifact] = true
	}
	remaining := b.MaxPlanBytes
	for i := range requested {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		req := &requested[i]
		e := nextwire.Edit{Artifact: req.Artifact, Observed: append([]nextwire.VersionID{}, req.Observed...)}
		if req.Kind == CandidateMemberCreate {
			creation := &nextwire.Creation{Anchor: scope.trust.anchor.ref}
			if _, err := rand.Read(creation.Nonce[:]); err != nil {
				return nil, err
			}
			e.Artifact = nextwire.CreatedArtifactID(*creation)
			if ids[e.Artifact] {
				return nil, artifact.ErrInvalid
			}
			ids[e.Artifact] = true
			e.Create = creation
		}
		if req.Value != nil {
			local := b
			local.MaxPlanBytes = remaining
			v, objects, err := candidateAuthorMaterial(ctx, scope.trust.anchor, req.Value, local)
			if err != nil {
				return nil, err
			}
			e.Value = v
			b.MaxChunks -= len(objects)
			for _, raw := range objects {
				remaining -= len(raw)
				chunks = append(chunks, raw)
			}
		}
		edits = append(edits, e)
	}
	return candidateSealMemberCommit(ctx, scope, card, edits, chunks, signer, remaining, b)
}
func candidateSealMemberCommit(ctx context.Context, scope *candidateAuthenticatedScope, card *nextwire.DeviceCard, edits []nextwire.Edit, chunks [][]byte, signer signing.Signer, remaining int, b CandidateCreationBudget) (*CandidateMemberCommitPlan, error) {
	a := scope.trust.anchor
	plain, err := nextwire.EncodeChangesPayload(&nextwire.ChangesPayload{ObservedAnchor: a.ref, Edits: edits}, b.Fixture.Payload)
	if err != nil {
		return nil, err
	}
	defer clear(plain)
	changes, id, err := nextcandidate.SealPack(a.body.Workspace, a.body.Scope, nextwire.Changes, scope.key, plain, b.Fixture.Payload.MaxBytes, b.Fixture.MaxPackBytes)
	if err != nil {
		return nil, err
	}
	if len(changes) > remaining {
		return nil, nextwire.ErrPayloadBudget
	}
	remaining -= len(changes)
	if err = candidateMemberPlanReserve(chunks, changes, b.Fixture.MaxRecordBytes, remaining); err != nil {
		return nil, err
	}
	body, _, err := nextwire.EncodeCommitBody(a.body.Workspace, a.body.Scope, a.ref, scope.trust.device, id, b.Fixture.MaxRecordBytes)
	if err != nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	sig, err := nextwire.SignStatement(nextwire.CommitStatement, body, card, signer, b.Fixture.MaxRecordBytes)
	if err != nil {
		return nil, err
	}
	wire, ref, err := nextwire.EncodeCommitEnvelope(body, sig, b.Fixture.MaxRecordBytes)
	if err != nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	if len(wire) > remaining {
		return nil, nextwire.ErrPayloadBudget
	}
	bundle := CandidateFixtureBundle{Role: CandidateFixtureCommitRoot, Owner: ref, Objects: append([][]byte{wire, changes}, chunks...)}
	_, locs, err := BuildCandidateFixtureReader([]CandidateFixtureBundle{bundle}, CandidateFixtureReaderBudget{MaxRoots: 1, MaxObjects: len(chunks) + 2, MaxBytes: b.MaxPlanBytes})
	if err != nil {
		return nil, err
	}
	versions := make([]nextwire.VersionID, len(edits))
	for i := range edits {
		versions[i] = nextwire.VersionID{Artifact: edits[i].Artifact, Commit: ref.Statement}
	}
	return &CandidateMemberCommitPlan{Commit: ref, Versions: versions, Locator: locs[0], Bundle: bundle}, nil
}

// Reserve the configured maximum canonical signed record and an upper
// bound of its exact descriptor manifest before invoking the signer.
// This conservative local plan budget does not weaken codec limits;
// an unknown signature size never triggers a signer on a too-small plan.
func candidateMemberPlanReserve(chunks [][]byte, changes []byte, recordMax, remaining int) error {
	if recordMax <= 0 || recordMax >= remaining {
		return nextwire.ErrPayloadBudget
	}
	descriptors := make([]candidateFixtureDescriptor, len(chunks)+2)
	descriptors[0].Bytes = uint64(recordMax)
	descriptors[1].Bytes = uint64(len(changes))
	for i, raw := range chunks {
		descriptors[i+2].Bytes = uint64(len(raw))
	}
	// Object IDs are fixed-size; actual sorted digest order changes no
	// CBOR descriptor length. Actual record length cannot exceed limit.
	_, err := artifact.EncodeBounded(descriptors, remaining-recordMax)
	if err != nil {
		return nextwire.ErrPayloadBudget
	}
	return nil
}
