package simulation

import (
	"fmt"
	"testing"
)

func TestCompoundMultiUserMatrix(t *testing.T) { //nolint:tparallel // its worlds run one after another: CI lanes own parallelism and -failfast stops before the next one
	t.Parallel()
	exploration(t)
	index := 0
	for _, control := range []string{"remove-writer", "demote-admin"} {
		for _, fault := range []string{"crash-before", "crash-after", "after"} {
			for _, resolution := range []string{"same", "different", "delete"} {
				index++
				if !ownsIndex(t, index-1) {
					continue
				}
				for seed := range uint64(4) {
					t.Run(fmt.Sprintf("%s/%s/%s/seed-%d", control, fault, resolution, seed), func(t *testing.T) {
						exercise(t, seed, Plan{Devices: 4, Compound: &CompoundCase{Control: control, Fault: fault, Resolution: resolution}})
					})
				}
			}
		}
	}
}
