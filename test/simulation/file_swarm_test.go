package simulation

import (
	"fmt"
	"testing"
)

func TestFileSwarmMatrix(t *testing.T) { //nolint:tparallel // its worlds run one after another: CI lanes own parallelism and -failfast stops before the next one
	t.Parallel()
	exploration(t)
	index := 0
	for devices := 2; devices <= 4; devices++ {
		for _, scene := range FileScenes {
			index++
			if !ownsIndex(t, index-1) {
				continue
			}
			for seed := range uint64(6) {
				t.Run(fmt.Sprintf("devices-%d/%s/seed-%d", devices, scene, seed), func(t *testing.T) {
					exercise(t, seed, Plan{Devices: devices, Files: &FileSwarmCase{Scene: scene, Rounds: 5}})
				})
			}
		}
	}
}
