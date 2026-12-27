package nexttrust_test

import (
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func TestCandidateMultiDevicePersonTreePathRefresh(t *testing.T) {
	t.Parallel()
	opt := multiFixtureOptions{count: 5, depth: 2}
	members := multiMembers(t, opt)
	f := buildMultiFixtureWithMembers(t, opt, members)
	d, pair := fixtureDeviceSeed(t, 230)
	third, thirdPair := fixtureDeviceSeed(t, 231)
	readers := make([]nexttrust.CandidateTreeEditRecipientForTest, 0, len(members))
	for i := range members {
		readers = append(readers, treeEditRecipient(&members[i]))
	}
	in := &nexttrust.CandidateMultiDeviceLeafForTestInput{Initial: treeEditInitial(f, &members[0]), Existing: treeEditRecipient(&members[1]), Added: nexttrust.CandidateTreeEditRecipientForTest{Device: d.id, Identity: pair.Identity}, AddedCard: d.wire, Third: nexttrust.CandidateTreeEditRecipientForTest{Device: third.id, Identity: thirdPair.Identity}, ThirdCard: third.wire, Seats: treeEditSeats(members, nextwire.DeviceID{}, nil), Readers: readers}
	out, err := nexttrust.CandidateRotateMultiDeviceLeafForTest(t.Context(), f.reader, in, members[0].device.signer, candidateBudget)
	if err != nil || out.Slot != members[1].slot || out.AddedRecipients != 6 || out.ThirdRecipients != 7 || out.RemovedRecipients != 6 || !out.NewDeviceDeniedOld || !out.ThirdDeniedBefore || !out.RemovedDeviceDeniedNew || out.AddedObjects != 3 || out.ThirdObjects != 3 || out.RemovedObjects != 3 {
		t.Fatal(out, err)
	}
	t.Logf("actual same-person stable slot%d leaf replacement: add second device author%d reads/%d introduced, %d actual recipients/%d opens; add third device author%d reads/%d introduced, %d recipients/%d opens; remove original device author%d reads/%d introduced, %d actual recipients/%d opens; new device cannot old seed, removed device cannot new seed/parent", out.Slot, out.AddedReads, out.AddedObjects, out.AddedRecipients, out.AddedOpens, out.ThirdReads, out.ThirdObjects, out.ThirdRecipients, out.ThirdOpens, out.RemovedReads, out.RemovedObjects, out.RemovedRecipients, out.RemovedOpens)
}
