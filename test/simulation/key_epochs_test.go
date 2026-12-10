package simulation

import (
	"fmt"
	"testing"
)

func TestKeyEpochMatrix(t *testing.T) {
	t.Parallel()
	exploration(t)
	for index, kind := range KeyEpochs {
		if !ownsIndex(t, index) {
			continue
		}
		for seed := range uint64(6) {
			t.Run(fmt.Sprintf("%s/seed-%d", kind, seed), func(t *testing.T) { t.Parallel(); exercise(t, seed, Plan{Devices: 4, KeyEpoch: kind}) })
		}
	}
}

func TestKeyEpochSmoke(t *testing.T) {
	t.Parallel()
	for _, kind := range KeyEpochs {
		t.Run(kind, func(t *testing.T) { t.Parallel(); exercise(t, 41, Plan{Devices: 4, KeyEpoch: kind}) })
	}
}
