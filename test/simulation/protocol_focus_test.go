package simulation

import (
	"fmt"
	"testing"
)

// TestProtocolHotspots runs the protocol walk weighted towards the areas
// where it found most bugs: Control forks with concurrent role changes,
// writes racing a storage move or a founding, writes racing compactions, and
// transient storage faults. Seed S takes focus (S-9000)%4 and 2+((S-9000)/4)%4
// devices.
func TestProtocolHotspots(t *testing.T) {
	t.Parallel()
	exploration(t)
	seeds := integer(t, "ENBU_SIM_HOTSPOT_SEEDS", 48)
	for i := range seeds {
		if !ownsIndex(t, i) {
			continue
		}
		seed := uint64(9000 + i)
		focus := ProtocolFocuses[i%len(ProtocolFocuses)]
		devices := 2 + (i/len(ProtocolFocuses))%4
		t.Run(fmt.Sprintf("%s/devices-%d/seed-%d", focus, devices, seed), func(t *testing.T) {
			t.Parallel()
			exercise(t, seed, Plan{Devices: devices, Protocol: new(GenerateProtocolFocus(seed, devices, 4, focus))})
		})
	}
}

// TestProtocolHotspotRegressions replays hotspot seeds that found bugs.
// 9491: a device that may not change roles met a fork on opening, and once
// an admin joined it, changeMembers looked for the change in the join as
// if it had been published there and reported success. 9188: a member found
// a fork after the admin change that forked it had returned control_forked,
// which the model did not allow until another admin operation joined it.
func TestProtocolHotspotRegressions(t *testing.T) {
	t.Parallel()
	for _, seed := range []uint64{9188, 9491} {
		i := int(seed - 9000)
		focus := ProtocolFocuses[i%len(ProtocolFocuses)]
		devices := 2 + (i/len(ProtocolFocuses))%4
		t.Run(fmt.Sprintf("%s/devices-%d/seed-%d", focus, devices, seed), func(t *testing.T) {
			t.Parallel()
			exercise(t, seed, Plan{Devices: devices, Protocol: new(GenerateProtocolFocus(seed, devices, 4, focus))})
		})
	}
}

// TestLifecyclePurges runs the lifecycle walk weighted towards purges racing
// writes (GenerateLifecyclePurge). Seed S takes 2+(S-12000)%3 devices.
func TestLifecyclePurges(t *testing.T) {
	t.Parallel()
	exploration(t)
	seeds := integer(t, "ENBU_SIM_PURGE_SEEDS", 32)
	for i := range seeds {
		if !ownsIndex(t, i) {
			continue
		}
		seed := uint64(12000 + i)
		devices := 2 + i%3
		t.Run(fmt.Sprintf("devices-%d/seed-%d", devices, seed), func(t *testing.T) {
			t.Parallel()
			exercise(t, seed, Plan{Devices: devices, Lifecycle: new(GenerateLifecyclePurge(seed, devices, 4))})
		})
	}
}

// Each focus draws its area far more often than the plain walk does.
func TestProtocolFocusWeighsItsArea(t *testing.T) {
	t.Parallel()
	count := func(c ProtocolCase, kinds ...string) int {
		n := 0
		for _, round := range c.Rounds {
			for _, session := range round {
				for _, op := range session {
					for _, k := range kinds {
						if op.Kind == k || (k == "fault" && op.Method != "") {
							n++
						}
					}
				}
			}
		}
		return n
	}
	areas := map[ProtocolFocus][]string{
		FocusFork:    {"grant", "revoke", "remove"},
		FocusMove:    {"migrate", "refound"},
		FocusCompact: {"compact"},
		FocusFault:   {"fault"},
	}
	for focus, kinds := range areas {
		plain, focused := 0, 0
		for seed := range uint64(200) {
			plain += count(GenerateProtocol(seed, 4, 4), kinds...)
			focused += count(GenerateProtocolFocus(seed, 4, 4, focus), kinds...)
		}
		if focused < 2*plain {
			t.Errorf("%s: %d operations of its area against %d in the plain walk", focus, focused, plain)
		}
	}
}
