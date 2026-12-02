package simulation

import (
	"fmt"
	"testing"
)

func TestKeyEpochMatrix(t *testing.T) { //nolint:tparallel // its worlds run one after another: CI lanes own parallelism and -failfast stops before the next one
	t.Parallel()
	exploration(t)
	for index, kind := range KeyEpochs {
		if !ownsIndex(t, index) {
			continue
		}
		for seed := range uint64(6) {
			t.Run(fmt.Sprintf("%s/seed-%d", kind, seed), func(t *testing.T) { exercise(t, seed, Plan{Devices: 4, KeyEpoch: kind}) })
		}
	}
}

func TestKeyEpochSmoke(t *testing.T) { //nolint:tparallel // its worlds run one after another: CI lanes own parallelism and -failfast stops before the next one
	t.Parallel()
	for _, kind := range KeyEpochs {
		t.Run(kind, func(t *testing.T) { exercise(t, 41, Plan{Devices: 4, KeyEpoch: kind}) })
	}
}
