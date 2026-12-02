package app

import (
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
	if listed := compactionRecords(t, alice); len(stored) != len(listed) {
		t.Fatalf("storage holds %d records, the Control lists %d", len(stored), len(listed))
	}
}
