package simulation

import (
	"fmt"
	"testing"
)

func TestProtocolSessionsSmoke(t *testing.T) { //nolint:tparallel // its worlds run one after another: CI lanes own parallelism and -failfast stops before the next one
	t.Parallel()
	for seed := uint64(400); seed < 404; seed++ {
		devices := 3 + int(seed%3)
		t.Run(fmt.Sprintf("devices-%d/seed-%d", devices, seed), func(t *testing.T) {
			exercise(t, seed, Plan{Devices: devices, Protocol: new(GenerateProtocol(seed, devices, 3))})
		})
	}
}

func TestProtocolSessions(t *testing.T) { //nolint:tparallel // its worlds run one after another: CI lanes own parallelism and -failfast stops before the next one
	t.Parallel()
	exploration(t)
	seeds := integer(t, "ENBU_SIM_PROTOCOL_SEEDS", 48)
	for i := range seeds {
		if !ownsIndex(t, i) {
			continue
		}
		seed := uint64(2000 + i)
		devices := 2 + i%4
		t.Run(fmt.Sprintf("devices-%d/seed-%d", devices, seed), func(t *testing.T) {
			exercise(t, seed, Plan{Devices: devices, Protocol: new(GenerateProtocol(seed, devices, 4))})
		})
	}
}
