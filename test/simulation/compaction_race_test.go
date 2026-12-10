package simulation

import (
	"fmt"
	"testing"
)

func TestCompactionLatePublicationAndCrashRecovery(t *testing.T) {
	t.Parallel()
	exploration(t)
	index := 0
	for _, publication := range []string{"valid", "junk", "missing", "corrupt", "offline", "cancelled"} {
		for _, fault := range []string{"", "before", "after", "cancel", "crash-before", "crash-after"} {
			if (publication == "offline" || publication == "cancelled") && fault != "" {
				continue
			}
			index++
			if !ownsIndex(t, index-1) {
				continue
			}
			for seed := range uint64(4) {
				t.Run(fmt.Sprintf("%s/%s/seed-%d", publication, fault, seed), func(t *testing.T) {
					t.Parallel()
					exercise(t, seed, Plan{Devices: 3, CompactionRace: &CompactionRaceCase{Publication: publication, Fault: fault}})
				})
			}
		}
	}
}

func TestCompactionKeepsStateUnderNewControl(t *testing.T) {
	t.Parallel()
	exercise(t, 0, Plan{Devices: 3, CompactionRace: &CompactionRaceCase{Publication: "new-control"}})
}
