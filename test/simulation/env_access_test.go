package simulation

import (
	"fmt"
	"testing"
)

func TestEnvAccessWalks(t *testing.T) { //nolint:tparallel // its worlds run one after another: CI lanes own parallelism and -failfast stops before the next one
	t.Parallel()
	exploration(t)
	for seed := range uint64(24) {
		if !ownsIndex(t, int(seed)) {
			continue
		}
		t.Run(fmt.Sprintf("seed-%d", seed), func(t *testing.T) {
			exercise(t, seed, Plan{Devices: 4, EnvAccess: GenerateEnvAccess(seed, 4, 16)})
		})
	}
}

func TestEnvAccessSmoke(t *testing.T) {
	t.Parallel()
	exercise(t, 53, Plan{Devices: 4, EnvAccess: GenerateEnvAccess(53, 4, 16)})
	// Every step at least once, in an order that revokes after granting.
	var steps []EnvAccessStep
	for _, op := range []string{"restrict", "write", "grant-viewer", "plant", "write", "grant-editor", "write", "revoke-editor", "write", "revoke-viewer", "write", "revoke-member", "unrestrict", "write", "grant-member", "write"} {
		steps = append(steps, EnvAccessStep{Op: op, Device: 1})
	}
	exercise(t, 54, Plan{Devices: 4, EnvAccess: steps})
	// Device 1 reads a value written while it could not, through the key
	// chain, then loses access: that value is exposed to it.
	exercise(t, 55, Plan{Devices: 4, EnvAccess: []EnvAccessStep{
		{Op: "restrict", Device: 1}, {Op: "grant-editor", Device: 2}, {Op: "write", Device: 2},
		{Op: "unrestrict", Device: 1}, {Op: "revoke-member", Device: 1},
	}})
}
