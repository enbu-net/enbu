package simulation

import (
	"fmt"
	"testing"
)

func TestTeamMembershipWriteMatrix(t *testing.T) { //nolint:tparallel // its worlds run one after another: CI lanes own parallelism and -failfast stops before the next one
	t.Parallel()
	exploration(t)
	for index, control := range TeamControls {
		if !ownsIndex(t, index) {
			continue
		}
		for _, write := range TeamWrites {
			for seed := range uint64(4) {
				t.Run(fmt.Sprintf("%s/%s/seed-%d", control, write, seed), func(t *testing.T) {
					exercise(t, seed, Plan{Devices: 4, Team: &TeamCase{Control: control, Write: write}})
				})
			}
		}
	}
}
