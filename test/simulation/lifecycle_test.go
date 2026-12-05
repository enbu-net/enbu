package simulation

import (
	"fmt"
	"testing"
)

func TestLifecycleSessionsSmoke(t *testing.T) {
	t.Parallel()
	for seed := uint64(500); seed < 504; seed++ {
		devices := 2 + int(seed%3)
		t.Run(fmt.Sprintf("devices-%d/seed-%d", devices, seed), func(t *testing.T) {
			t.Parallel()
			exercise(t, seed, Plan{Devices: devices, Lifecycle: new(GenerateLifecycle(seed, devices, 3))})
		})
	}
}

func TestLifecycleSessions(t *testing.T) {
	t.Parallel()
	exploration(t)
	seeds := integer(t, "ENBU_SIM_LIFECYCLE_SEEDS", 32)
	for i := range seeds {
		if !ownsIndex(t, i) {
			continue
		}
		seed := uint64(5000 + i)
		devices := 2 + i%3
		t.Run(fmt.Sprintf("devices-%d/seed-%d", devices, seed), func(t *testing.T) {
			t.Parallel()
			exercise(t, seed, Plan{Devices: devices, Lifecycle: new(GenerateLifecycle(seed, devices, 4))})
		})
	}
}
