package nextrepo_test

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextrepo"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

const materialWireLimit = (4 << 20) + (64 << 10)

func creationBudget() nexttrust.CandidateCreationBudget {
	fixture := verifyBudget()
	fixture.MaxPackBytes = materialWireLimit
	fixture.Material = nexttrust.CandidateFixtureMaterialBudget{MaxRequests: 1, MaxChunks: 2, MaxFetchedBytes: 8 << 20, MaxPackBytes: materialWireLimit}
	return nexttrust.CandidateCreationBudget{Fixture: fixture, MaxMaterialBytes: 8 << 20, MaxChunks: 2, MaxPlanBytes: 16 << 20}
}
func creationMetadata() nextwire.Metadata {
	return nextwire.Metadata{Name: "encrypted document name example", MediaType: "application/octet-stream", Merge: nextwire.MergeOpaque, Tags: []string{}, Annotations: map[string]string{}}
}
func TestCandidateFreshInlineAndMultiChunkCreation(t *testing.T) {
	t.Parallel()
	s, pair := newDevice(t)
	gen, err := nextrepo.PrepareCandidateGenesis(t.Context(), s, pair.PublicKey, "owner", genesisBudget())
	if err != nil {
		t.Fatal(err)
	}
	original, _, err := nexttrust.BuildCandidateFixtureReader(gen.Bundles, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 5, MaxObjects: 32, MaxBytes: 8 << 20})
	if err != nil {
		t.Fatal(err)
	}
	b := creationBudget()
	var first *nexttrust.CandidateCreationPlan
	for _, blob := range []bool{false, true} {
		data := []byte("private content marker for authoring")
		if blob {
			data = make([]byte, int(nextwire.MaterialChunkBytes)+17)
			copy(data, []byte("private content marker for authoring"))
			for i := 40; i < len(data); i++ {
				data[i] = byte(i % 251)
			}
		}
		req := &nexttrust.CandidateCreationInput{Metadata: creationMetadata(), Data: data, Blob: blob}
		plan, err := nextrepo.PrepareCandidateCreation(t.Context(), original, inputFor(gen, pair), s, req, b)
		if err != nil || plan == nil {
			t.Fatal(err)
		}
		wantObjects := 2
		if blob {
			wantObjects = 4
		}
		if len(plan.Bundle.Objects) != wantObjects || plan.Commit.Statement != plan.Version.Commit || plan.Locator.Owner != plan.Commit {
			t.Fatal("invalid plan shape")
		}
		verifyCreation(t, gen, plan, inputFor(gen, pair), data, b)
		for _, raw := range plan.Bundle.Objects {
			if bytes.Contains(raw, []byte(req.Metadata.Name)) || bytes.Contains(raw, []byte("private content marker for authoring")) {
				t.Fatal("plaintext escaped encrypted plan")
			}
		}
		if !blob {
			first = plan
		} else if first.Version.Artifact == plan.Version.Artifact || first.Commit == plan.Commit {
			t.Fatal("creation identity repeated")
		}
	}
	// Prepare never mutates or publishes into the source reader.
	if result, err := nexttrust.RunCandidateFixtureReplay(t.Context(), original, inputFor(gen, pair), b.Fixture); err != nil || result == nil || len(result.Live) != 0 {
		t.Fatal(result, err)
	}
}
func verifyCreation(t *testing.T, gen *nextrepo.CandidateGenesisPlan, p *nexttrust.CandidateCreationPlan, in *nexttrust.CandidateFixtureInput, data []byte, b nexttrust.CandidateCreationBudget) {
	t.Helper()
	bundles := append(append([]nexttrust.CandidateFixtureBundle{}, gen.Bundles...), p.Bundle)
	reader, locs, err := nexttrust.BuildCandidateFixtureReader(bundles, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 6, MaxObjects: 64, MaxBytes: 32 << 20})
	if err != nil || locs[len(locs)-1] != p.Locator {
		t.Fatal(err)
	}
	in.Commits = []nexttrust.CandidateFixtureLocator{p.Locator}
	in.MaterialReads = []nexttrust.CandidateFixtureMaterialRequest{{Version: p.Version, Mode: nexttrust.CandidateMaterialFull, Source: nexttrust.CandidateMaterialReplayRoot}}
	out, err := nexttrust.RunCandidateFixtureReplay(t.Context(), reader, in, b.Fixture)
	if err != nil || out == nil || len(out.Live) != 1 || out.Live[0] != p.Version || len(out.Applied) != 1 || len(out.MaterialReads) != 1 || out.MaterialReads[0].Digest != nextwire.Digest(sha256.Sum256(data)) || out.MaterialReads[0].VerifiedBytes != uint64(len(data)) {
		t.Fatal(out, err)
	}
}
func TestCandidateCreationRequiresMatchingWriterAndBudgets(t *testing.T) {
	t.Parallel()
	s, pair := newDevice(t)
	other, wrong := newDevice(t)
	gen, err := nextrepo.PrepareCandidateGenesis(t.Context(), s, pair.PublicKey, "owner", genesisBudget())
	if err != nil {
		t.Fatal(err)
	}
	reader, _, err := nexttrust.BuildCandidateFixtureReader(gen.Bundles, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 5, MaxObjects: 32, MaxBytes: 8 << 20})
	if err != nil {
		t.Fatal(err)
	}
	req := &nexttrust.CandidateCreationInput{Metadata: creationMetadata(), Data: []byte("private"), Blob: true}
	b := creationBudget()
	if p, err := nextrepo.PrepareCandidateCreation(t.Context(), reader, inputFor(gen, pair), other, req, b); p != nil || !errors.Is(err, artifact.ErrAuthority) {
		t.Fatal(p, err)
	}
	if p, err := nextrepo.PrepareCandidateCreation(t.Context(), reader, inputFor(gen, wrong), s, req, b); p != nil || !errors.Is(err, artifact.ErrAuthority) {
		t.Fatal(p, err)
	}
	b.MaxChunks = 0
	if p, err := nextrepo.PrepareCandidateCreation(t.Context(), reader, inputFor(gen, pair), s, req, b); p != nil || !errors.Is(err, nextwire.ErrPayloadBudget) {
		t.Fatal(p, err)
	}
	b = creationBudget()
	first, err := nextrepo.PrepareCandidateCreation(t.Context(), reader, inputFor(gen, pair), s, req, b)
	if err != nil {
		t.Fatal(err)
	}
	second, err := nextrepo.PrepareCandidateCreation(t.Context(), reader, inputFor(gen, pair), s, req, b)
	if err != nil {
		t.Fatal(err)
	}
	if first.Version.Artifact == second.Version.Artifact || first.Commit == second.Commit || bytes.Equal(first.Bundle.Objects[2], second.Bundle.Objects[2]) {
		t.Fatal("fresh nonce/DEK/creation not separated")
	}
	verifyCreation(t, gen, first, inputFor(gen, pair), req.Data, b)
	verifyCreation(t, gen, second, inputFor(gen, pair), req.Data, b)
}
