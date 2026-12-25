package nexttrust

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
	"github.com/enbu-net/enbu/pkg/signing"
)

type CandidateMultiDeviceLeafForTestInput struct {
	Third           CandidateTreeEditRecipientForTest
	ThirdCard       []byte
	Initial         CandidateFixtureInput
	Existing, Added CandidateTreeEditRecipientForTest
	AddedCard       []byte
	Seats           []nextwire.Seat
	Readers         []CandidateTreeEditRecipientForTest
}
type CandidateMultiDeviceLeafForTestResult struct {
	ThirdReads, ThirdObjects, ThirdRecipients, ThirdOpens                                                                int
	ThirdDeniedBefore                                                                                                    bool
	Slot                                                                                                                 uint64
	AddedReads, RemovedReads, AddedObjects, RemovedObjects, AddedRecipients, RemovedRecipients, AddedOpens, RemovedOpens int
	NewDeviceDeniedOld, RemovedDeviceDeniedNew                                                                           bool
}
type candidateMultiReplaceFixture struct {
	anchors []nextwire.RecordRef
	reader  *CandidateFixtureReader
	scope   *candidateAuthenticatedScope
	plan    *candidateTreePathPlan
}

func (f *candidateMultiReplaceFixture) close() { f.scope.close(); f.plan.close() }

// This is actual signed tree/seat-layer measurement only. The supplied
// new card and synthetic seats do not claim real Join authorization,
// a changed roster, a whole accepted membership Anchor or ownership.
func CandidateRotateMultiDeviceLeafForTest(ctx context.Context, source *CandidateFixtureReader, in *CandidateMultiDeviceLeafForTestInput, signer signing.Signer, b CandidateFixtureBudget) (*CandidateMultiDeviceLeafForTestResult, error) {
	if source == nil || in == nil || signer == nil || in.Existing.Identity == nil || in.Added.Identity == nil || in.Third.Identity == nil {
		return nil, artifact.ErrInvalid
	}
	return secretmem.Run(func() (*CandidateMultiDeviceLeafForTestResult, error) {
		r, err := source.candidateOperation()
		if err != nil {
			return nil, err
		}
		t, err := checkCandidateInitialTrust(ctx, r, &in.Initial, b)
		if err != nil {
			return nil, err
		}
		old, _, err := candidateDeriveScope(ctx, r, t, in.Initial.Identity, b)
		if err != nil {
			return nil, err
		}
		defer old.close()
		if in.Existing.Device == t.device || in.Added.Device == in.Existing.Device || in.Third.Device == in.Existing.Device || in.Third.Device == in.Added.Device || !signer.Public().Equal(t.card.Key) {
			return nil, artifact.ErrAuthority
		}
		oldLeaf, err := candidateFindLeaf(ctx, r, t, old.root, in.Existing.Device, b)
		if err != nil {
			return nil, err
		}
		if !candidateExactLeafDevices(oldLeaf.leaf, []nextwire.DeviceID{in.Existing.Device}) {
			return nil, ErrCandidateMembershipTransition
		}
		existingCard, err := candidateCard(ctx, r, t, in.Existing.Device, b)
		if err != nil {
			return nil, err
		}
		addedCard, id, err := nextwire.DecodeDeviceCard(in.AddedCard, b.MaxRecordBytes)
		if err != nil || id != in.Added.Device {
			return nil, ErrReference
		}
		if _, err = candidateFindLeaf(ctx, r, t, old.root, in.Added.Device, b); !errors.Is(err, artifact.ErrAuthority) {
			return nil, ErrCandidateMembershipTransition
		}
		if raw, err := age.Decrypt(oldLeaf.wrap, in.Added.Identity); err == nil {
			clear(raw)
			return nil, ErrCandidateMembershipTransition
		}
		result := &CandidateMultiDeviceLeafForTestResult{Slot: oldLeaf.leaf.Index, NewDeviceDeniedOld: true}
		third, id, err := nextwire.DecodeDeviceCard(in.ThirdCard, b.MaxRecordBytes)
		if err != nil || id != in.Third.Device {
			return nil, ErrReference
		}
		return candidateRunMultiDeviceLeafForTest(ctx, source, old, oldLeaf, existingCard, addedCard, third, in, signer, result, b)
	})
}
func candidateRunMultiDeviceLeafForTest(ctx context.Context, source *CandidateFixtureReader, old *candidateAuthenticatedScope, oldLeaf *candidateLocatedLeaf, existingCard, addedCard, thirdCard *nextwire.DeviceCard, in *CandidateMultiDeviceLeafForTestInput, signer signing.Signer, out *CandidateMultiDeviceLeafForTestResult, b CandidateFixtureBudget) (*CandidateMultiDeviceLeafForTestResult, error) {
	addedDevice := candidateLeafDevice{id: in.Added.Device, card: addedCard}
	devices := []candidateLeafDevice{{id: in.Existing.Device, card: existingCard}, addedDevice}
	seats := append(slices.Clone(in.Seats), nextwire.Seat{Device: in.Added.Device, Leaf: &out.Slot})
	plus, err := candidateMakeMultiReplacementForTest(ctx, source, old, oldLeaf, devices, seats, in, signer, b, []nextwire.RecordRef{in.Initial.Anchor.Owner})
	if err != nil {
		return nil, fmt.Errorf("first replacement: %w", err)
	}
	defer plus.close()
	readers := append(slices.Clone(in.Readers), in.Added)
	out.AddedRecipients, out.AddedOpens, err = candidateCheckMultiReadersForTest(ctx, plus, readers, b)
	if err != nil {
		return nil, err
	}
	out.AddedReads, out.AddedObjects = plus.plan.reads, len(plus.plan.introduced)
	thirdDevice := candidateLeafDevice{id: in.Third.Device, card: thirdCard}
	three, err := candidateExpandThirdDeviceForTest(ctx, plus, append(devices, thirdDevice), seats, readers, in, signer, out, b)
	if err != nil {
		return nil, err
	}
	defer three.close()
	seats = append(seats, nextwire.Seat{Device: in.Third.Device, Leaf: &out.Slot})
	readers = append(readers, in.Third)
	return candidateRemoveOriginalDeviceForTest(ctx, three, []candidateLeafDevice{addedDevice, thirdDevice}, seats, readers, in, signer, out, b)
}
func candidateExpandThirdDeviceForTest(ctx context.Context, plus *candidateMultiReplaceFixture, devices []candidateLeafDevice, seats []nextwire.Seat, readers []CandidateTreeEditRecipientForTest, in *CandidateMultiDeviceLeafForTestInput, signer signing.Signer, out *CandidateMultiDeviceLeafForTestResult, b CandidateFixtureBudget) (*candidateMultiReplaceFixture, error) {
	if _, err := candidateFindLeaf(ctx, plus.reader, plus.scope.trust, plus.scope.root, in.Third.Device, b); !errors.Is(err, artifact.ErrAuthority) {
		return nil, ErrCandidateMembershipTransition
	}
	oldLeaf, err := candidateFindLeaf(ctx, plus.reader, plus.scope.trust, plus.scope.root, in.Existing.Device, b)
	if err != nil {
		return nil, err
	}
	for _, wrap := range oldLeaf.leaf.Wraps {
		if raw, err := age.Decrypt(wrap.Wrap, in.Third.Identity); err == nil {
			clear(raw)
			return nil, ErrCandidateMembershipTransition
		}
	}
	out.ThirdDeniedBefore = true
	nextSeats := append(slices.Clone(seats), nextwire.Seat{Device: in.Third.Device, Leaf: &out.Slot})
	three, err := candidateMakeMultiReplacementForTest(ctx, plus.reader, plus.scope, oldLeaf, devices, nextSeats, in, signer, b, plus.anchors)
	if err != nil {
		return nil, err
	}
	out.ThirdRecipients, out.ThirdOpens, err = candidateCheckMultiReadersForTest(ctx, three, append(slices.Clone(readers), in.Third), b)
	if err != nil {
		three.close()
		return nil, err
	}
	out.ThirdReads, out.ThirdObjects = three.plan.reads, len(three.plan.introduced)
	return three, nil
}
func candidateRemoveOriginalDeviceForTest(ctx context.Context, current *candidateMultiReplaceFixture, devices []candidateLeafDevice, seats []nextwire.Seat, readers []CandidateTreeEditRecipientForTest, in *CandidateMultiDeviceLeafForTestInput, signer signing.Signer, out *CandidateMultiDeviceLeafForTestResult, b CandidateFixtureBudget) (*CandidateMultiDeviceLeafForTestResult, error) {
	prior, err := candidateFindLeaf(ctx, current.reader, current.scope.trust, current.scope.root, in.Existing.Device, b)
	if err != nil {
		return nil, err
	}
	remainingSeats := slices.DeleteFunc(slices.Clone(seats), func(s nextwire.Seat) bool { return s.Device == in.Existing.Device })
	minus, err := candidateMakeMultiReplacementForTest(ctx, current.reader, current.scope, prior, devices, remainingSeats, in, signer, b, current.anchors)
	if err != nil {
		return nil, fmt.Errorf("removal replacement: %w", err)
	}
	defer minus.close()
	remainingReaders := slices.DeleteFunc(slices.Clone(readers), func(r CandidateTreeEditRecipientForTest) bool { return r.Device == in.Existing.Device })
	out.RemovedRecipients, out.RemovedOpens, err = candidateCheckMultiReadersForTest(ctx, minus, remainingReaders, b)
	if err != nil {
		return nil, err
	}
	out.RemovedReads, out.RemovedObjects = minus.plan.reads, len(minus.plan.introduced)
	if err = candidateCheckRemovedTreePathForTest(ctx, minus.reader, current.scope, minus.scope.trust, minus.scope.root, minus.plan, prior, &in.Existing, b); err != nil {
		return nil, err
	}
	leaf, err := candidateFindLeaf(ctx, minus.reader, minus.scope.trust, minus.scope.root, in.Added.Device, b)
	if err != nil {
		return nil, err
	}
	for _, wrap := range leaf.leaf.Wraps {
		if raw, err := age.Decrypt(wrap.Wrap, in.Existing.Identity); err == nil {
			clear(raw)
			return nil, ErrCandidateRemovedLeafRetained
		}
	}
	out.RemovedDeviceDeniedNew = true
	return out, nil
}

func candidateMakeMultiReplacementForTest(ctx context.Context, source *CandidateFixtureReader, old *candidateAuthenticatedScope, prior *candidateLocatedLeaf, devices []candidateLeafDevice, seats []nextwire.Seat, in *CandidateMultiDeviceLeafForTestInput, signer signing.Signer, b CandidateFixtureBudget, refs []nextwire.RecordRef) (*candidateMultiReplaceFixture, error) {
	raw, id, pub, err := candidateAuthorMultiDeviceLeaf(old.trust.anchor.body, prior.leaf.Person, prior.leaf.Index, devices, old.trust.device, b)
	if err != nil {
		return nil, err
	}
	edit := &candidateTreePathEdit{slot: prior.leaf.Index, remove: prior.path[len(prior.path)-1].seal.Child, add: &candidateTreeAuthorChild{slot: prior.leaf.Index & 3, id: id, pub: pub}, leafWire: raw}
	bad := *edit
	badChild := *edit.add
	badChild.slot ^= 1
	bad.add = &badChild
	if wrong, err := candidateEditAuthenticatedTree(ctx, source, old, &bad, b); wrong != nil || err == nil {
		if wrong != nil {
			wrong.close()
		}
		return nil, ErrCandidateMembershipTransition
	}
	if wrong, _, _, err := candidateAuthorMultiDeviceLeaf(old.trust.anchor.body, prior.leaf.Person, prior.leaf.Index, append(slices.Clone(devices), devices[0]), old.trust.device, b); wrong != nil || err == nil {
		return nil, ErrCandidateMembershipTransition
	}
	plan, err := candidateEditAuthenticatedTree(ctx, source, old, edit, b)
	if err != nil {
		return nil, fmt.Errorf("tree author: %w", err)
	}
	keep := false
	defer func() {
		if !keep {
			plan.close()
		}
	}()

	reader, t, _, err := candidateBuildEditedTreeReadback(ctx, source, old, plan, seats, signer, b, refs)
	if err != nil {
		return nil, fmt.Errorf("signed tree readback: %w", err)
	}
	next, _, err := candidateDeriveScope(ctx, reader, t, in.Initial.Identity, b)
	if err != nil {
		return nil, err
	}
	target := candidateTreeReplacement{slot: prior.leaf.Index, person: prior.leaf.Person, oldLeaf: edit.remove}
	for _, w := range prior.leaf.Wraps {
		target.before = append(target.before, w.Device)
	}
	for _, d := range devices {
		target.after = append(target.after, d.id)
	}
	pair := &candidateTreeSplitReaderForTest{old: source, current: reader, prior: old.trust.anchorRoot}
	if err = candidateVerifyTreeReplacement(ctx, pair, old, next, target, b); err != nil {
		next.close()
		return nil, err
	}
	wrong := target
	wrong.after = append(slices.Clone(target.after), target.after[0])
	if err = candidateVerifyTreeReplacement(ctx, pair, old, next, wrong, b); err == nil {
		next.close()
		return nil, ErrCandidateMembershipTransition
	}
	keep = true
	return &candidateMultiReplaceFixture{reader: reader, scope: next, plan: plan, anchors: append(slices.Clone(refs), t.anchor.ref)}, nil
}
func candidateCheckMultiReadersForTest(ctx context.Context, f *candidateMultiReplaceFixture, readers []CandidateTreeEditRecipientForTest, b CandidateFixtureBudget) (int, int, error) {
	opens := 0
	for _, r := range readers {
		leaf, err := candidateFindLeaf(ctx, f.reader, f.scope.trust, f.scope.root, r.Device, b)
		if err != nil {
			return 0, 0, err
		}
		secret, count, err := candidateOpenRootSecret(f.scope.trust, leaf, r.Identity)
		if err != nil {
			return 0, 0, err
		}
		same := bytes.Equal(secret, f.plan.secret)
		clear(secret)
		if !same {
			return 0, 0, artifact.ErrAuthority
		}
		opens += count
	}
	return len(readers), opens, nil
}
