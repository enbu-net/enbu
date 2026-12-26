package nexttrust

import (
	"context"
	"fmt"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
	"github.com/enbu-net/enbu/pkg/signing"
)

// CandidateBoundedFixtureForTest incrementally constructs real signed and
// encrypted candidate roots after an independently verified first Cut.
// This test-only state avoids quadratic authoring revalidation when
// creating the measurement fixture; fresh verification remains public.
type CandidateBoundedFixtureForTest struct {
	Bundles  []CandidateFixtureBundle
	Sequence CandidateFixtureSequenceInput
}

func BuildCandidateBoundedFixtureForTest(ctx context.Context, bundles []CandidateFixtureBundle, initial *CandidateFixtureSequenceInput, signer signing.Signer, target int, b *CandidateBoundedAuthorBudget) (*CandidateBoundedFixtureForTest, error) {
	if b == nil || initial == nil || len(initial.Epochs) != 1 || target < 1 || target > b.Sequence.MaxCuts {
		return nil, artifact.ErrInvalid
	}
	return secretmem.Run(func() (*CandidateBoundedFixtureForTest, error) {
		current := append([]CandidateFixtureBundle{}, bundles...)
		in := *initial
		in.Epochs = append([]CandidateFixtureEpoch{}, initial.Epochs...)
		rb := CandidateFixtureReaderBudget{MaxRoots: 5 + 4*target, MaxObjects: 32 + target*(target+16), MaxBytes: 64 << 20}
		reader, _, err := BuildCandidateFixtureReader(current, rb)
		if err != nil {
			return nil, err
		}
		s, err := candidateOpenBounded(ctx, reader, &in, nil, b.Sequence)
		if err != nil {
			return nil, err
		}
		defer s.scope.close()
		for seq := 2; seq <= target; seq++ {
			update, err := s.authorUpdate(ctx, signer, &CandidateUpdateInput{Expected: s.snapshot.candidates[0].Version, Value: CandidateCreationInput{Metadata: nextwire.Metadata{Name: "bounded fixture", MediaType: "application/octet-stream", Merge: nextwire.MergeOpaque, Tags: []string{}, Annotations: map[string]string{}}, Data: []byte(fmt.Sprintf("cut-%d", seq))}}, b)
			if err != nil {
				return nil, err
			}
			current = append(current, update.Bundle)
			reader, _, err = BuildCandidateFixtureReader(current, rb)
			if err != nil {
				return nil, err
			}
			cut, err := s.authorCut(ctx, reader, &update.Locator, signer, b)
			if err != nil {
				return nil, err
			}
			current = append(current, cut.Bundles...)
			reader, _, err = BuildCandidateFixtureReader(current, rb)
			if err != nil {
				return nil, err
			}
			if err := s.step(ctx, reader, &update.Locator, &cut.Cut, false, b.Sequence); err != nil {
				return nil, err
			}
			if err := s.checkFinalHistoryOwnership(ctx, reader, b.Sequence.Fixture); err != nil {
				return nil, err
			}
			in.Epochs = append(in.Epochs, CandidateFixtureEpoch{Commits: []CandidateFixtureLocator{update.Locator}, Cut: cut.Cut})
		}
		return &CandidateBoundedFixtureForTest{Bundles: current, Sequence: in}, nil
	})
}
