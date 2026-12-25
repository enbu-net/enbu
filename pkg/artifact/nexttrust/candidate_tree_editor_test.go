package nexttrust_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func treeEditSeats(members []fixtureMember, exclude nextwire.DeviceID, add *fixtureMember) []nextwire.Seat {
	seats := make([]nextwire.Seat, 0, len(members)+1)
	for i := range members {
		m := &members[i]
		if m.device.id == exclude {
			continue
		}
		seats = append(seats, nextwire.Seat{Device: m.device.id, Leaf: &m.slot})
	}
	if add != nil {
		seats = append(seats, nextwire.Seat{Device: add.device.id, Leaf: &add.slot})
	}
	return seats
}
func treeEditRecipient(m *fixtureMember) nexttrust.CandidateTreeEditRecipientForTest {
	return nexttrust.CandidateTreeEditRecipientForTest{Device: m.device.id, Identity: m.pair.Identity}
}
func treeEditNewMember(t *testing.T, slot uint64) *fixtureMember {
	t.Helper()
	d, p := fixtureDeviceSeed(t, 230)
	return &fixtureMember{device: d, pair: p, person: nextwire.PersonID{230}, slot: slot}
}
func treeEditInitial(f candidateBuilt, owner *fixtureMember) nexttrust.CandidateFixtureInput {
	in := f.in
	in.Device = owner.device.id
	in.Identity = owner.pair.Identity
	in.Commits = nil
	in.PathMode = nexttrust.CandidateFixtureDirectPath
	return in
}
func TestCandidateTreePathEditorCapacityGrowth(t *testing.T) {
	t.Parallel()
	for _, count := range []int{4, 16} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			t.Parallel()
			depth := uint64(1)
			if count == 16 {
				depth = 2
			}
			opt := multiFixtureOptions{count: count, depth: depth}
			members := multiMembers(t, opt)
			f := buildMultiFixtureWithMembers(t, opt, members)
			newM := treeEditNewMember(t, uint64(count))
			readers := make([]nexttrust.CandidateTreeEditRecipientForTest, 0, len(members)+1)
			for i := range members {
				readers = append(readers, treeEditRecipient(&members[i]))
			}
			readers = append(readers, treeEditRecipient(newM))
			in := &nexttrust.CandidateTreeEditInputForTest{Initial: treeEditInitial(f, &members[0]), Slot: newM.slot, AddCard: newM.device.wire, AddPerson: newM.person, NewSeats: treeEditSeats(members, nextwire.DeviceID{}, newM), Readers: readers}
			got, err := nexttrust.CandidateEditTreeForTest(t.Context(), f.reader, in, members[0].device.signer, candidateBudget)
			if err != nil || got.OldDepth != depth || got.NewDepth != depth+1 || got.Introduced != int(depth)+3 || got.PathReads != 4 || got.Retained != 4 || got.Readers != count+1 || got.RecipientHPKEOpens != (count+1)*int(depth+1) {
				t.Fatal(got, err)
			}
			t.Logf("capacity %d→%d: %d prior object reads, %d introduced objects, %d exact retained child IDs, %d actual recipient opens", count, count+1, got.PathReads, got.Introduced, got.Retained, got.RecipientHPKEOpens)
			if count == 4 {
				// Sparse target much further than one capacity boundary.
				far := *newM
				far.slot = 999
				sparse := *in
				sparse.Slot = far.slot
				sparse.NewSeats = treeEditSeats(members, nextwire.DeviceID{}, &far)
				got, err := nexttrust.CandidateEditTreeForTest(t.Context(), f.reader, &sparse, members[0].device.signer, candidateBudget)
				if err != nil || got.NewDepth != 5 || got.Introduced != 10 || got.PathReads != 4 || got.RecipientHPKEOpens != 25 {
					t.Fatal(got, err)
				}
			}

			bad := candidateBudget
			bad.MaxTreeDepth = depth
			if got, err := nexttrust.CandidateEditTreeForTest(t.Context(), f.reader, in, members[0].device.signer, bad); got != nil || !errors.Is(err, nextwire.ErrPayloadBudget) {
				t.Fatal(got, err)
			}
			occupied := *in
			occupied.Slot = 0
			if got, err := nexttrust.CandidateEditTreeForTest(t.Context(), f.reader, &occupied, members[0].device.signer, candidateBudget); got != nil || !errors.Is(err, nexttrust.ErrCandidateMembershipTransition) {
				t.Fatal(got, err)
			}
		})
	}
}
func checkDenseTreeEditor(t *testing.T, f candidateBuilt, members []fixtureMember, b nexttrust.CandidateFixtureBudget) {
	t.Helper()
	owner := &members[0]
	newM := treeEditNewMember(t, 1000)
	in := &nexttrust.CandidateTreeEditInputForTest{Initial: treeEditInitial(f, owner), Slot: newM.slot, AddCard: newM.device.wire, AddPerson: newM.person, NewSeats: treeEditSeats(members, nextwire.DeviceID{}, newM), Readers: []nexttrust.CandidateTreeEditRecipientForTest{treeEditRecipient(owner), treeEditRecipient(&members[1]), treeEditRecipient(&members[420]), treeEditRecipient(newM)}}
	got, err := nexttrust.CandidateEditTreeForTest(t.Context(), f.reader, in, owner.device.signer, b)
	if err != nil || got.NewDepth != 5 || got.Introduced != 6 || got.PathReads > 20 || got.Readers != 4 || got.RecipientHPKEOpens != 20 {
		t.Fatal(got, err)
	}
	t.Logf("1000→1001 dense tree path: %d prior object reads, %d introduced, %d exact retained child IDs, %d actual recipient opens", got.PathReads, got.Introduced, got.Retained, got.RecipientHPKEOpens)
	removed := &members[420]
	target := treeEditRecipient(removed)
	in = &nexttrust.CandidateTreeEditInputForTest{Initial: treeEditInitial(f, owner), Slot: removed.slot, Removed: &target, NewSeats: treeEditSeats(members, removed.device.id, nil), Readers: []nexttrust.CandidateTreeEditRecipientForTest{treeEditRecipient(owner), treeEditRecipient(&members[1]), treeEditRecipient(&members[421])}}
	got, err = nexttrust.CandidateEditTreeForTest(t.Context(), f.reader, in, owner.device.signer, b)
	if err != nil || got.NewDepth != 5 || got.Introduced != 5 || got.PathReads > 20 || got.Readers != 3 || got.RecipientHPKEOpens != 15 || !got.RemovedPathKeysDenied {
		t.Fatal(got, err)
	}
	t.Logf("1000→999 dense tree path: %d prior object reads, %d introduced, %d exact retained child IDs, %d actual recipient opens, removed path keys denied", got.PathReads, got.Introduced, got.Retained, got.RecipientHPKEOpens)
}

func TestCandidateTreePathEditorPrunesEmptyBranch(t *testing.T) {
	t.Parallel()
	opt := multiFixtureOptions{depth: 3}
	members := multiMembers(t, opt)
	f := buildMultiFixtureWithMembers(t, opt, members)
	target := treeEditRecipient(&members[1])
	in := &nexttrust.CandidateTreeEditInputForTest{Initial: treeEditInitial(f, &members[0]), Slot: members[1].slot, Removed: &target, NewSeats: treeEditSeats(members, members[1].device.id, nil), Readers: []nexttrust.CandidateTreeEditRecipientForTest{treeEditRecipient(&members[0]), treeEditRecipient(&members[2])}}
	got, err := nexttrust.CandidateEditTreeForTest(t.Context(), f.reader, in, members[0].device.signer, candidateBudget)
	if err != nil || got.Introduced != 1 || got.PathReads != 5 || got.NewDepth != 3 || got.Retained != 2 || !got.RemovedPathKeysDenied || got.RecipientHPKEOpens != 6 {
		t.Fatal(got, err)
	}
}
