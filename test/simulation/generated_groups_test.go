package simulation

import (
	"fmt"
	"reflect"
	"testing"
)

func TestGeneratedGroupsUseDistinctDevicesAndPreservePriorState(t *testing.T) {
	t.Parallel()
	for devices := 2; devices <= 8; devices++ {
		actions := Generate(19, 64, devices)
		groups := 0
		for _, action := range actions {
			if action.Kind != "parallel" {
				continue
			}
			groups++
			c := action.Parallel
			if c == nil || len(c.Devices) != 2 || c.Devices[0] == c.Devices[1] {
				t.Fatalf("invalid generated group: %+v", c)
			}
			for _, device := range c.Devices {
				if device < 0 || device >= devices {
					t.Fatalf("invalid device %d", device)
				}
			}
		}
		if groups != 4 {
			t.Fatalf("expected four concurrent groups, got %d", groups)
		}
		if !reflect.DeepEqual(actions, Generate(19, 64, devices)) {
			t.Fatal("generation not deterministic")
		}
	}
	exercise(t, 901, Plan{Devices: 4, Actions: []Action{
		{Kind: "add", Device: 2, Key: "BEFORE", Value: "must survive"},
		{Kind: "parallel", Parallel: &ConcurrentCase{Left: "edit", Right: "delete", SameKey: true, Devices: []int{2, 3}, Compact: true}},
		{Kind: "restart", Device: 2},
		{Kind: "parallel", Parallel: &ConcurrentCase{Left: "import", Right: "sync", Devices: []int{1, 2}}},
		{Kind: "compact", Device: 0},
		{Kind: "rejoin", Device: 2},
		{Kind: "read", Device: 3},
	}})
}
func TestGeneratedConcurrentWorkloads(t *testing.T) { //nolint:tparallel // its worlds run one after another: CI lanes own parallelism and -failfast stops before the next one
	t.Parallel()
	exploration(t)
	for devices := 3; devices <= 8; devices++ {
		for seed := range uint64(4) {
			if !ownsIndex(t, (devices-3)*4+int(seed)) {
				continue
			}
			t.Run(fmt.Sprintf("devices-%d/seed-%d", devices, seed), func(t *testing.T) {
				exercise(t, seed+3000, Plan{Devices: devices, Actions: Generate(seed, 32, devices)})
			})
		}
	}
}
