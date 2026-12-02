package simulation

import (
	"fmt"
	"testing"
)

func TestStorageMoveSmoke(t *testing.T) {
	t.Parallel()
	for _, kind := range StorageMoves {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			exercise(t, 41, Plan{Devices: 3, Scenario: "storage-move-" + kind})
		})
	}
}

func TestStorageMoveMatrix(t *testing.T) { //nolint:tparallel // its worlds run one after another: CI lanes own parallelism and -failfast stops before the next one
	t.Parallel()
	exploration(t)
	for index, kind := range StorageMoves {
		if !ownsIndex(t, index) {
			continue
		}
		for seed := range uint64(8) {
			t.Run(fmt.Sprintf("%s/seed-%d", kind, seed), func(t *testing.T) {
				exercise(t, seed, Plan{Devices: 3, Scenario: "storage-move-" + kind})
			})
		}
	}
}
