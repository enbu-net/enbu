package next

import (
	"errors"
	"testing"

	wire "github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func TestRemovalReviewBudget(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		count  int
		size   uint64
		review bool
	}{
		{1, 1 << 40, true},
		{1, 4 * ChunkSize, false},
		{2, 2*ChunkSize + 1, true},
		{64, 1, false},
		{65, 1, true},
	} {
		v := emptyView(Scope{9})
		for i := range tc.count {
			key := wire.VersionID{Artifact: wire.ArtifactID{byte(i + 1)}, Commit: wire.StatementID{byte(i + 1)}}
			d := stream{ID: ID{byte(i + 1)}, Key: make([]byte, 32), Size: tc.size}
			value, err := d.value("file")
			if err != nil {
				t.Fatal(err)
			}
			v.live[key] = &wire.SnapshotCandidate{Version: key, Value: value}
			v.applied = append(v.applied, key.Commit)
		}
		err := v.removalReview(DeviceID{1}, Reader)
		if (err != nil) != tc.review || tc.review && !errors.Is(err, ErrReviewRequired) {
			t.Fatal(tc, err)
		}
		v.applied = nil
		if err = v.removalReview(DeviceID{1}, Reader); err != nil {
			t.Fatal("verified bodies counted against interactive budget", err)
		}
		v.close()
	}
}
