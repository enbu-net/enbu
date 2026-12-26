package nexttrust

import (
	"context"
	"slices"

	agefile "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
)

type ScalePromotionRoleForTest struct {
	Selection  CandidateExistingDeviceSelection
	Rights     []nextwire.RosterRight
	Generation uint64
	Path       []nextwire.ObjectID
	Horizon    nextwire.RecordRef
}

func InspectScalePromotionRoleForTest(ctx context.Context, source *CandidateDeltaFixtureReader, public *CandidateFixtureInput, current *CandidateScaleAuthorityReceipt, device nextwire.DeviceID, identity *agefile.HybridIdentity, b CandidateFixtureBudget) (*ScalePromotionRoleForTest, error) {
	if source == nil || public == nil || public.Identity != nil || !current.valid() || identity == nil {
		return nil, artifact.ErrInvalid
	}
	return secretmem.Run(func() (*ScalePromotionRoleForTest, error) {
		p := current.proof
		r, err := source.openScaleOperation(p, nil)
		if err != nil {
			return nil, err
		}
		t, err := checkCandidatePublicInitialTrust(ctx, r, public, b)
		if err != nil {
			return nil, err
		}
		if t.anchor.ref != p.anchors[0] || t.grant.ref != p.value.Grant || t.grant.root.ref != p.value.Root || public.PathMode != p.pathMode || public.Device != p.value.Device {
			return nil, ErrCandidatePinIdentity
		}
		a, err := readHistoricalAnchorForTest(ctx, r, t, p, p.value.Sequence, b)
		if err != nil {
			return nil, err
		}
		scope, err := candidateOpenTransitionScope(ctx, r, candidateTransitionTrust(t, a, &p.cut.Anchor, device), identity, b)
		if err != nil {
			return nil, err
		}
		defer scope.close()
		role, err := scope.roleFor(ctx, r, device, nil, b)
		if err != nil {
			return nil, err
		}
		if role.person.Leaf == nil || len(role.person.Devices) != 1 || role.person.Devices[0].Device != device || a.body.Horizon == nil {
			return nil, ErrCandidateMembershipTransition
		}
		return &ScalePromotionRoleForTest{Selection: CandidateExistingDeviceSelection{Device: device, Person: role.person.ID, Slot: *role.person.Leaf, Approval: role.person.Devices[0].Approval}, Rights: slices.Clone(role.person.Rights), Generation: a.body.Keys.Generation, Path: slices.Clone(role.positionalPath), Horizon: *a.body.Horizon}, nil
	})
}
