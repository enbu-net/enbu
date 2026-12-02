package simulation

import (
	"bytes"
	"fmt"
	"testing"

	"github.com/enbu-net/enbu/pkg/policy"
)

func TestConcurrentAccessMatrix(t *testing.T) { //nolint:tparallel // its worlds run one after another: CI lanes own parallelism and -failfast stops before the next one
	t.Parallel()
	exploration(t)
	for index, kind := range AccessRaces {
		if !ownsIndex(t, index) {
			continue
		}
		for seed := range uint64(4) {
			t.Run(fmt.Sprintf("%s/seed-%d", kind, seed), func(t *testing.T) { exercise(t, seed, Plan{Devices: 4, AccessRace: kind}) })
		}
	}
}

func TestAccessRaceSmoke(t *testing.T) { //nolint:tparallel // its worlds run one after another: CI lanes own parallelism and -failfast stops before the next one
	t.Parallel()
	for _, kind := range AccessRaces {
		t.Run(kind, func(t *testing.T) { exercise(t, 37, Plan{Devices: 4, AccessRace: kind}) })
	}
}

// The policy races mean nothing if the narrower policy is the default one:
// a change to default.rego must update the fixture.
func TestNarrowerPolicyChangesTheDefault(t *testing.T) {
	t.Parallel()
	if bytes.Equal(narrowerPolicy(), policy.DefaultSource()) {
		t.Fatal("narrowerPolicy no longer changes the default policy")
	}
}
