package simulation

import (
	"fmt"
	"testing"
)

func TestConcurrentAdminMatrix(t *testing.T) {
	t.Parallel()
	exploration(t)
	for index, kind := range AdminRaces {
		if !ownsIndex(t, index) {
			continue
		}
		for seed := range uint64(4) {
			t.Run(fmt.Sprintf("%s/seed-%d", kind, seed), func(t *testing.T) { t.Parallel(); exercise(t, seed, Plan{Devices: 5, AdminRace: kind}) })
		}
	}
}
