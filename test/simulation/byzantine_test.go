package simulation

import (
	"fmt"
	"testing"
)

func TestByzantineWalks(t *testing.T) {
	t.Parallel()
	exploration(t)
	seeds := integer(t, "ENBU_SIM_BYZANTINE_SEEDS", 32)
	for seed := range uint64(seeds) {
		if !ownsIndex(t, int(seed)) {
			continue
		}
		t.Run(fmt.Sprintf("seed-%d", seed), func(t *testing.T) {
			t.Parallel()
			exercise(t, seed, Plan{Devices: 5, Byzantine: GenerateByzantine(seed, 24)})
		})
	}
}

// byzantineScript is every forged change once, by the admin that reads
// nothing and by the device without a role, then the attacks that need a
// history: a Control forged where the admin was still a member, a writer that
// loses its right, plants a late revision and has the admin vouch for it, key
// bundles the two made themselves, an admin that lost its role and forks from
// before, and an admin that voids the branch device 0 wrote on.
func byzantineScript() []ByzantineStep {
	var steps []ByzantineStep
	for _, mutation := range ByzantineMutations {
		for _, actor := range []int{1, 2} {
			steps = append(steps, ByzantineStep{Op: byzantineForge, Device: actor, Mutation: mutation, Target: actor})
		}
	}
	forge := func(actor int, mutation string, target, back int) ByzantineStep {
		return ByzantineStep{Op: byzantineForge, Device: actor, Mutation: mutation, Target: target, Back: back}
	}
	return append(steps,
		forge(1, "viewer", 2, 3),
		ByzantineStep{Op: byzantineWrite, Device: 3},
		ByzantineStep{Op: "revoke-member", Device: 3},
		ByzantineStep{Op: byzantinePlant, Device: 3},
		ByzantineStep{Op: byzantineForge, Device: 1, Mutation: "rename", Target: 4, Takeover: true},
		ByzantineStep{Op: byzantineWrite, Device: 4},
		ByzantineStep{Op: byzantineKeys, Device: 2},
		ByzantineStep{Op: byzantineWrite, Device: 0},
		ByzantineStep{Op: byzantineKeys, Device: 1},
		ByzantineStep{Op: byzantineWrite, Device: 4},
		// Device 0 makes device 3 a member while its other session opens
		// dev to every member: no head lets device 3 read dev, so neither
		// does their join.
		ByzantineStep{Op: "restrict", Device: 3},
		// Device 4 writes under a role device 0 just gave it, while device
		// 0's other session, still before that, changes something else.
		ByzantineStep{Op: "grant-editor", Device: 4},
		ByzantineStep{Op: byzantineWrite, Device: 4},
		forge(0, "admin", 3, 2),
		forge(0, "member", 3, 0),
		forge(0, "unrestrict", 3, 1),
		ByzantineStep{Op: byzantineWrite, Device: 3},
		ByzantineStep{Op: "revoke-editor", Device: 4},
		// Device 2 becomes an admin; device 1 loses the role, and what it
		// then forks from before changes nothing, not even a name.
		forge(1, "admin", 2, 0),
		ByzantineStep{Op: "demote", Device: 3},
		forge(2, "rename", 3, 0),
		forge(1, "admin", 4, 2),
		forge(1, "remove", 4, 3),
		ByzantineStep{Op: byzantineWrite, Device: 4},
		// Device 0 writes on a Control device 1 signed; device 2 removes
		// device 1 from before it, which discards that branch. The write
		// stays.
		ByzantineStep{Op: "promote", Device: 3},
		forge(1, "admin", 4, 0),
		ByzantineStep{Op: byzantineWrite, Device: 0},
		forge(2, "remove", 1, 1),
		ByzantineStep{Op: byzantineWrite, Device: 4},
		// Device 4 loses its right and plants a late revision. Device 2
		// takes the same right away on a Control beside device 0's and
		// vouches for the revision there, then removes device 4 on a
		// Control from before the one the revision names and vouches again:
		// device 0's Control did not list it, and a Control on another
		// branch took nothing from the history the revision names.
		ByzantineStep{Op: "revoke-member", Device: 4},
		ByzantineStep{Op: byzantinePlant, Device: 4},
		ByzantineStep{Op: byzantineForge, Device: 2, Mutation: "unmember", Target: 4, Back: 1, Takeover: true},
		ByzantineStep{Op: byzantineWrite, Device: 0},
		ByzantineStep{Op: byzantinePlant, Device: 4},
		ByzantineStep{Op: byzantineForge, Device: 2, Mutation: "remove", Target: 4, Back: 3, Takeover: true},
		ByzantineStep{Op: byzantineWrite, Device: 0},
	)
}

func TestByzantineSmoke(t *testing.T) {
	t.Parallel()
	exercise(t, 61, Plan{Devices: 5, Byzantine: byzantineScript()})
	exercise(t, 62, Plan{Devices: 5, Byzantine: GenerateByzantine(62, 24)})
}

// TestByzantineSpecWalk is a walk in which a join would count the branch of
// a removed admin and make another device an admin through it, were every
// branch to stand: the Byzantine oracle misses that, and only the check
// against spec/control.qnt that ends every world catches it
// (spec/revoked-changes-nothing; mutation join-counts-discarded-branch).
func TestByzantineSpecWalk(t *testing.T) {
	t.Parallel()
	exercise(t, 43, Plan{Devices: 5, Byzantine: GenerateByzantine(43, 24)})
}
