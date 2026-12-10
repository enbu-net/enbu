package simulation

import "math/rand/v2"

// ProtocolFocus is an area where the protocol walk found most of its bugs.
// GenerateProtocolFocus draws its cases like GenerateProtocol, but with the
// operations of that area far more often and in more combinations.
type ProtocolFocus string

const (
	// FocusFork: two admins change roles and remove devices at once, forking
	// the Control, while those devices write and faults strike.
	FocusFork ProtocolFocus = "fork"
	// FocusMove: the founder migrates or founds the workspace again while
	// the other admin changes the Control (a stale change forks the old
	// one) and everyone writes.
	FocusMove ProtocolFocus = "move"
	// FocusCompact: admins compact while everyone writes, and storage
	// deletes and fetches fail.
	FocusCompact ProtocolFocus = "compact"
	// FocusFault: transient storage faults on most operations, role changes
	// among them.
	FocusFault ProtocolFocus = "fault"
)

// ProtocolFocuses are the focuses in the order seeds take them.
var ProtocolFocuses = []ProtocolFocus{FocusFork, FocusMove, FocusCompact, FocusFault}

// Each focus weighs the ways an operation goes (the cases of
// generateProtocol): 0 restart, 1 crash, 2–4 an admin's role change or
// removal, 5 the founder compacts, 6 the founder moves the workspace, 7–11 a
// read or write, 12 a fault, 13 a fault in a role change, 14 an admin
// compacts. A way that does not apply to a device (a move by a device other
// than the founder) leaves it a read or write.
var focusWeights = map[ProtocolFocus][protocolDraws]int{
	//           0  1  2  3  4  5  6  7  8  9 10 11 12 13 14
	FocusFork:    {1, 1, 4, 4, 4, 0, 0, 1, 1, 1, 1, 1, 2, 3, 0},
	FocusMove:    {1, 1, 2, 2, 2, 0, 8, 1, 1, 1, 1, 1, 2, 1, 0},
	FocusCompact: {1, 1, 1, 1, 1, 4, 0, 1, 1, 1, 1, 1, 3, 1, 5},
	FocusFault:   {1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 6, 6, 1},
}

// GenerateProtocolFocus draws a case of `rounds` rounds for `devices`
// devices weighted towards focus, with two admins whenever there are three
// devices or more, so their changes can fork the Control.
func GenerateProtocolFocus(seed uint64, devices, rounds int, focus ProtocolFocus) ProtocolCase {
	r := rand.New(rand.NewPCG(seed, 0x464f4355))
	weights := focusWeights[focus]
	total := 0
	for _, w := range weights {
		total += w
	}
	return generateProtocol(r, devices, rounds, devices >= 3, func() int {
		n := r.IntN(total)
		for x, w := range weights {
			if n < w {
				return x
			}
			n -= w
		}
		return protocolDraws - 1
	})
}

// GenerateLifecyclePurge draws a lifecycle case weighted towards purges
// racing writes: device 0 changes an environment in three operations of four,
// purging it in half of them, and one operation in three meets a storage
// fault.
func GenerateLifecyclePurge(seed uint64, devices, rounds int) LifecycleCase {
	r := rand.New(rand.NewPCG(seed, 0x50555247))
	return generateLifecycle(r, devices, rounds, lifecycleOdds{
		admin: func() bool { return r.IntN(4) != 0 },
		kind:  func() string { return []string{"purge", "purge", "purge", "drop", "rename", "create"}[r.IntN(6)] },
		fault: func() bool { return r.IntN(3) == 0 },
	})
}
