package simulation

import (
	"fmt"
	"testing"
)

func TestFileSwarmMatrix(t *testing.T) {
	t.Parallel()
	exploration(t)
	index := 0
	for devices := 2; devices <= 4; devices++ {
		for _, scene := range FileScenes {
			index++
			if !ownsIndex(t, index-1) {
				continue
			}
			for seed := uint64(0); seed < 6; seed++ {
				t.Run(fmt.Sprintf("devices-%d/%s/seed-%d", devices, scene, seed), func(t *testing.T) {
					exercise(t, seed, Plan{Devices: devices, Files: &FileSwarmCase{Scene: scene, Rounds: 5}})
				})
			}
		}
	}
}
