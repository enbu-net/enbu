package simulation

import (
	"fmt"
	"testing"
)

func TestConcurrentAccessMatrix(t *testing.T) {
	t.Parallel()
	exploration(t)
	for index, kind := range AccessRaces {
		if !ownsIndex(t, index) {
			continue
		}
		for seed := uint64(0); seed < 4; seed++ {
			t.Run(fmt.Sprintf("%s/seed-%d", kind, seed), func(t *testing.T) { exercise(t, seed, Plan{Devices: 4, AccessRace: kind}) })
		}
	}
}

func TestAccessRaceSmoke(t *testing.T) {
	t.Parallel()
	for _, kind := range AccessRaces {
		t.Run(kind, func(t *testing.T) { exercise(t, 37, Plan{Devices: 4, AccessRace: kind}) })
	}
}
