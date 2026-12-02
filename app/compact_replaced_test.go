package app

import (
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/storage"
)

// A compaction that deletes no revision still deletes the records it
// replaced: its own record lists what they did, and no later compaction
// reads them again.
func TestACompactionDeletesTheRecordsItReplaces(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	editTimes(t, alice, 3)
	for range 2 {
		if _, err := alice.CompactHistory(bg, "default", 2); err != nil {
			t.Fatal(err)
		}
	}
	editTimes(t, alice, 1)
	result, err := alice.CompactHistory(bg, "default", 2)
	if err != nil || result.Deleted != 0 {
		t.Fatalf("third compaction = %+v, %v, want nothing deleted", result, err)
	}
	s, err := alice.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	stored, err := alice.Storage.Discover(bg, storage.KindCompaction, storage.StateScope(s.workspace, s.resource("default")))
	if err != nil {
		t.Fatal(err)
	}
	listed := compactionRecords(t, alice)
	slices.Sort(stored)
	slices.Sort(listed)
	if len(listed) == 0 || !slices.Equal(stored, listed) {
		t.Fatalf("storage holds records %v, the Control lists %v", stored, listed)
	}
}
