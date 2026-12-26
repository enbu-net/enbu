package nexttrust

import (
	"context"
	"crypto/rand"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
	"github.com/enbu-net/enbu/pkg/signing"
)

type MemberDirectEditForTest struct {
	Artifact         nextwire.ArtifactID
	Created, Deleted bool
	Observed         []nextwire.VersionID
}
type MemberDirectRecordForTest struct {
	Statement nextwire.StatementID
	Author    nextwire.DeviceID
	Edits     []MemberDirectEditForTest
}
type MemberDirectReplayForTest struct {
	Applied          []nextwire.StatementID
	Live, Tombstones []nextwire.VersionID
	Records          []MemberDirectRecordForTest
	Material         []CandidateFixtureMaterialObservation
}

// Independent actual recipient replay of signed current roots. The
// reader need not own Write or any Authority private identity. Exposes
// only IDs, verified source authors/edit shape and material digests.
func InspectMemberDirectReplayForTest(ctx context.Context, source *CandidateFixtureOCIReader, in *CandidateMemberWriterInput, versions []nextwire.VersionID, b CandidateFixtureBudget) (*MemberDirectReplayForTest, error) {
	if source == nil || in == nil || !in.Receipt.valid() || in.Receipt.membership == nil || in.Receipt.value != in.Expected || in.Initial.Identity != nil || in.Identity == nil || len(versions) > b.Material.MaxRequests {
		return nil, artifact.ErrInvalid
	}
	return secretmem.Run(func() (*MemberDirectReplayForTest, error) {
		reader, err := source.candidateOperation()
		if err != nil {
			return nil, err
		}
		scope, err := candidateOpenMemberWriterScope(ctx, reader, in, b)
		if err != nil {
			return nil, err
		}
		defer scope.close()
		w, err := candidateOpenMemberWriterReplay(ctx, reader, scope, &in.Receipt.cut.Snapshot, in.Selected, b)
		if err != nil {
			return nil, err
		}
		defer w.close()
		out := &MemberDirectReplayForTest{Applied: slices.Clone(w.core.applied)}
		for _, v := range w.core.live {
			if v.Value == nil {
				out.Tombstones = append(out.Tombstones, v.Version)
			} else {
				out.Live = append(out.Live, v.Version)
			}
		}
		for _, r := range w.records {
			rec := MemberDirectRecordForTest{Statement: r.ref.Statement, Author: r.author}
			for _, e := range r.changes.Edits {
				rec.Edits = append(rec.Edits, MemberDirectEditForTest{Artifact: e.Artifact, Created: e.Create != nil, Deleted: e.Value == nil, Observed: slices.Clone(e.Observed)})
			}
			out.Records = append(out.Records, rec)
		}
		material := &candidateMaterialContext{reader: reader, budget: b.Material}
		for _, id := range versions {
			v := candidateFindVersion(w.core.live, id)
			if v == nil || v.Value == nil {
				return nil, ErrCandidateMaterialUnavailable
			}
			if material.budget.MaxRequests < 1 {
				return nil, nextwire.ErrPayloadBudget
			}
			material.budget.MaxRequests--
			loc := w.snapshotRoot
			kind := CandidateMaterialSuccessorRoot
			if root, ok := w.roots[id.Commit]; ok {
				loc = root
				kind = CandidateMaterialReplayRoot
			}
			got, err := material.readSelected(ctx, &CandidateFixtureMaterialRequest{Version: id, Mode: CandidateMaterialFull, Source: kind}, &candidateMaterialSource{value: v.Value, anchor: scope.trust.anchor, locator: &loc})
			if err != nil {
				return nil, err
			}
			out.Material = append(out.Material, *got)
		}
		return out, nil
	})
}

// Test-only correctly signed current member sources with exact complete
// descriptor inventory but invalid material digest or DEK. They are
// never a result of the production candidate writer author.
func PrepareBadMemberMaterialForTest(ctx context.Context, source *CandidateFixtureOCIReader, in *CandidateMemberWriterInput, signer signing.Signer, req *CandidateCreationInput, b CandidateCreationBudget) ([]HistoricalMaterialFixturePlanForTest, error) {
	if source == nil || in == nil || !in.Receipt.valid() || in.Receipt.membership == nil || in.Expected != in.Receipt.value || in.Initial.Identity != nil || in.Identity == nil || signer == nil || req == nil || !req.Blob || len(req.Data) == 0 {
		return nil, artifact.ErrInvalid
	}
	return secretmem.Run(func() ([]HistoricalMaterialFixturePlanForTest, error) {
		reader, err := source.candidateOperation()
		if err != nil {
			return nil, err
		}
		scope, err := candidateOpenMemberWriterScope(ctx, reader, in, b.Fixture)
		if err != nil {
			return nil, err
		}
		defer scope.close()
		role := scope.roles[in.Device]
		if role == nil || !slices.Contains(role.person.Rights, nextwire.WriteRight) || !signer.Public().Equal(role.card.Key) {
			return nil, artifact.ErrAuthority
		}
		a := scope.trust.anchor
		creation := &nextwire.Creation{Anchor: a.ref}
		if _, err = rand.Read(creation.Nonce[:]); err != nil {
			return nil, err
		}
		value, chunks, err := candidateAuthorMaterial(ctx, a, req, b)
		if err != nil {
			return nil, err
		}
		defer candidateClearMemberValue(value)
		edit := []nextwire.Edit{{Artifact: nextwire.CreatedArtifactID(*creation), Create: creation, Observed: []nextwire.VersionID{}, Value: value}}
		value.Material.Blob.SHA256[0] ^= 1
		digest, err := sealHistoricalFixtureEditsForTest(ctx, scope, role.card, signer, edit, chunks, HistoricalMaterialWrongDigestForTest, b)
		if err != nil {
			return nil, err
		}
		value.Material.Blob.SHA256[0] ^= 1
		value.Material.Blob.DEK[0] ^= 1
		key, err := sealHistoricalFixtureEditsForTest(ctx, scope, role.card, signer, edit, chunks, HistoricalMaterialWrongAEADForTest, b)
		if err != nil {
			return nil, err
		}
		return []HistoricalMaterialFixturePlanForTest{*digest, *key}, nil
	})
}
