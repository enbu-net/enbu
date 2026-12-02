package simulation

import (
	"fmt"
	"testing"

	"github.com/anishathalye/porcupine"
	"github.com/enbu-net/enbu/pkg/apperr"
)

func TestLinearizableSessionsSmoke(t *testing.T) { //nolint:tparallel // its worlds run one after another: CI lanes own parallelism and -failfast stops before the next one
	t.Parallel()
	for seed := uint64(300); seed < 303; seed++ {
		t.Run(fmt.Sprintf("seed-%d", seed), func(t *testing.T) {
			exercise(t, seed, Plan{Devices: 2, Linearizable: new(GenerateLinearizable(seed, 2, 3))})
		})
	}
}

// Two rounds of writers forking on different keys leave a criss-cross: each
// head of the second round merges both heads of the first. Only one writer
// changed each key, so the merge must be clean.
func TestLinearizableCrissCross(t *testing.T) {
	t.Parallel()
	round := func(r int) [][]LinearOp {
		return [][]LinearOp{{{Kind: "set", Key: "K0", Value: fmt.Sprintf("r%d-left", r)}}, {{Kind: "set", Key: "K1", Value: fmt.Sprintf("r%d-right", r)}}}
	}
	exercise(t, 310, Plan{Devices: 2, Linearizable: &LinearizableCase{
		Rounds:  [][][]LinearOp{round(0), round(1), round(2)},
		Hold:    []string{"publish", "publish", "publish"},
		Compact: []bool{false, false, false},
	}})
}

func TestLinearizableSessions(t *testing.T) { //nolint:tparallel // its worlds run one after another: CI lanes own parallelism and -failfast stops before the next one
	t.Parallel()
	exploration(t)
	seeds := integer(t, "ENBU_SIM_LINEAR_SEEDS", 64)
	for i := range seeds {
		if !ownsIndex(t, i) {
			continue
		}
		seed := uint64(1000 + i)
		devices := 2 + i%4
		t.Run(fmt.Sprintf("devices-%d/seed-%d", devices, seed), func(t *testing.T) {
			exercise(t, seed, Plan{Devices: devices, Linearizable: new(GenerateLinearizable(seed, devices, 4))})
		})
	}
}

// history builds operations from [call, return] pairs in order.
type history []porcupine.Operation

func (h history) op(client int, call, ret int64, kind, key, value string, out linearOutput) history {
	in := linearInput{Kind: kind, Key: key, Value: value, Call: call, Return: ret}
	return append(h, porcupine.Operation{ClientId: client, Input: in, Call: call, Output: out, Return: ret})
}

// racing marks the last operation as one a compaction races.
func (h history) racing() history {
	in := h[len(h)-1].Input.(linearInput)
	in.Racing = true
	h[len(h)-1].Input = in
	return h
}

// escaping marks the last operation as one a successful compaction races.
func (h history) escaping() history {
	in := h[len(h)-1].Input.(linearInput)
	in.Racing, in.Escaping = true, true
	h[len(h)-1].Input = in
	return h
}

func ok() linearOutput { return linearOutput{} }

func code(c apperr.Code) linearOutput { return linearOutput{Code: string(c)} }

func read(values map[string]string) linearOutput { return linearOutput{Values: values} }

// The model must accept what the application promises and reject the classic
// anomalies; these histories pin both sides without running the application.
func TestLinearModel(t *testing.T) { //nolint:tparallel // its worlds run one after another: CI lanes own parallelism and -failfast stops before the next one
	t.Parallel()
	conflict := code(apperr.CodeEditConflict)
	resolve := linearOutput{Conflicts: map[string][]string{"K": {"a", "b"}}}
	for _, tc := range []struct {
		name string
		h    history
		want bool
	}{
		{"sequential overwrite", history{}.op(0, 1, 2, "set", "K", "a", ok()).op(1, 3, 4, "set", "K", "b", ok()).op(0, 5, 6, "read", "", "", read(map[string]string{"K": "b"})), true},
		{"lost update", history{}.op(0, 1, 2, "set", "K", "a", ok()).op(1, 3, 4, "set", "K", "b", ok()).op(0, 5, 6, "read", "", "", read(map[string]string{"K": "a"})), false},
		{"stale read", history{}.op(0, 1, 2, "set", "K", "a", ok()).op(1, 3, 4, "read", "", "", read(map[string]string{})), false},
		{"overlapping writes fork", history{}.op(0, 1, 4, "set", "K", "a", ok()).op(1, 2, 3, "set", "K", "b", ok()).op(0, 5, 6, "read", "", "", conflict).op(0, 7, 8, "resolve", "", "r", resolve).op(1, 9, 10, "read", "", "", read(map[string]string{"K": "r"})), true},
		{"overlapping writes need not fork", history{}.op(0, 1, 4, "set", "K", "a", ok()).op(1, 2, 3, "set", "K", "b", ok()).op(0, 5, 6, "read", "", "", read(map[string]string{"K": "a"})), true},
		{"sequential writes never fork", history{}.op(0, 1, 2, "set", "K", "a", ok()).op(1, 3, 4, "set", "K", "b", ok()).op(0, 5, 6, "read", "", "", conflict), false},
		{"fork of different keys composes", history{}.op(0, 1, 4, "set", "K", "a", ok()).op(1, 2, 3, "set", "L", "b", ok()).op(0, 5, 6, "read", "", "", read(map[string]string{"K": "a", "L": "b"})), true},
		{"fork drops a key", history{}.op(0, 1, 4, "set", "K", "a", ok()).op(1, 2, 3, "set", "L", "b", ok()).op(0, 5, 6, "read", "", "", read(map[string]string{"K": "a"})), false},
		{"conflict blocks writes", history{}.op(0, 1, 4, "set", "K", "a", ok()).op(1, 2, 3, "set", "K", "b", ok()).op(0, 5, 6, "read", "", "", conflict).op(0, 7, 8, "set", "L", "c", ok()), false},
		{"conflict reported for writes", history{}.op(0, 1, 4, "set", "K", "a", ok()).op(1, 2, 3, "set", "K", "b", ok()).op(0, 5, 6, "set", "L", "c", conflict), true},
		{"resolve sees a lost candidate", history{}.op(0, 1, 4, "set", "K", "a", ok()).op(1, 2, 3, "set", "K", "b", ok()).op(0, 5, 6, "resolve", "", "r", linearOutput{Conflicts: map[string][]string{"K": {"a"}}}), false},
		{"delete then edit is missing", history{}.op(0, 1, 2, "set", "K", "a", ok()).op(0, 3, 4, "delete", "K", "", ok()).op(1, 5, 6, "edit", "K", "b", code(apperr.CodeVariableMissing)), true},
		{"edit resurrects a deleted key", history{}.op(0, 1, 2, "set", "K", "a", ok()).op(0, 3, 4, "delete", "K", "", ok()).op(1, 5, 6, "edit", "K", "b", ok()), false},
		{"edit racing a delete forks", history{}.op(0, 1, 2, "set", "K", "a", ok()).op(0, 3, 6, "delete", "K", "", ok()).op(1, 4, 5, "edit", "K", "b", ok()).op(0, 7, 8, "resolve", "", "r", linearOutput{Conflicts: map[string][]string{"K": {deleted, "b"}}}), true},
		{"add racing a set of an existing key", history{}.op(0, 1, 2, "set", "K", "initial", ok()).op(0, 3, 6, "set", "K", "a", ok()).op(1, 4, 5, "add", "K", "b", ok()).op(0, 7, 8, "read", "", "", conflict), false},
		{"adds of an absent key fork", history{}.op(0, 1, 2, "delete", "K", "", ok()).op(0, 3, 6, "add", "K", "a", ok()).op(1, 4, 5, "add", "K", "b", ok()).op(0, 7, 8, "resolve", "", "r", resolve), true},
		{"add over an existing key", history{}.op(0, 1, 2, "set", "K", "a", ok()).op(1, 3, 4, "add", "K", "b", ok()), false},
		{"a missed write back to an earlier value leaves the conflict", history{}.op(0, 1, 2, "delete", "K", "", ok()).op(0, 3, 8, "add", "K", "a", ok()).op(1, 4, 5, "add", "K", "b", ok()).op(2, 7, 12, "delete", "K", "", ok()).op(1, 9, 10, "read", "", "", conflict).op(1, 13, 14, "read", "", "", read(map[string]string{"K": "b"})), true},
		{"a missed write to a new value keeps the conflict", history{}.op(0, 1, 2, "delete", "K", "", ok()).op(0, 3, 8, "add", "K", "a", ok()).op(1, 4, 5, "add", "K", "b", ok()).op(2, 7, 12, "edit", "K", "c", ok()).op(1, 9, 10, "read", "", "", conflict).op(1, 13, 14, "read", "", "", read(map[string]string{"K": "b"})), false},
		{"a failed write racing a compaction may join a conflict", history{}.op(0, 1, 4, "set", "K", "a", ok()).op(1, 2, 3, "set", "K", "b", ok()).op(2, 3, 6, "set", "K", "c", conflict).racing().op(0, 7, 8, "resolve", "", "r", linearOutput{Conflicts: map[string][]string{"K": {"a", "b", "c"}}}), true},
		{"a failed write joins no conflict without a compaction", history{}.op(0, 1, 4, "set", "K", "a", ok()).op(1, 2, 3, "set", "K", "b", ok()).op(2, 3, 6, "set", "K", "c", conflict).op(0, 7, 8, "resolve", "", "r", linearOutput{Conflicts: map[string][]string{"K": {"a", "b", "c"}}}), false},
		{"a failed add racing a compaction needs the key absent", history{}.op(0, 1, 2, "set", "K", "y", ok()).op(0, 3, 8, "set", "K", "a", ok()).op(1, 4, 5, "set", "K", "b", ok()).op(2, 6, 9, "add", "K", "c", conflict).racing().op(0, 10, 11, "resolve", "", "r", linearOutput{Conflicts: map[string][]string{"K": {"a", "b", "c"}}}), false},
		{"a failed write racing a compaction may land on another key", history{}.op(0, 1, 2, "set", "L", "y", ok()).op(0, 3, 8, "set", "K", "a", ok()).op(1, 4, 5, "set", "K", "b", ok()).op(2, 6, 9, "set", "L", "c", conflict).racing().op(0, 10, 11, "resolve", "", "r", linearOutput{Conflicts: map[string][]string{"K": {"a", "b"}}}).op(1, 12, 13, "read", "", "", read(map[string]string{"K": "r", "L": "c"})), true},
		{"a failed write that saw the conflict first joins none", history{}.op(0, 1, 4, "set", "K", "a", ok()).op(1, 2, 3, "set", "K", "b", ok()).op(2, 5, 6, "set", "K", "c", conflict).racing().op(0, 7, 8, "resolve", "", "r", linearOutput{Conflicts: map[string][]string{"K": {"a", "b", "c"}}}), false},
		{"a missed add replaces only the branch without the key", history{}.op(0, 1, 2, "set", "K", "y", ok()).op(0, 3, 8, "delete", "K", "", ok()).op(1, 4, 5, "set", "K", "b", ok()).op(2, 6, 9, "add", "K", "c", ok()).op(0, 10, 11, "resolve", "", "r", linearOutput{Conflicts: map[string][]string{"K": {"b", "c"}}}), true},
		{"a missed add does not replace a branch holding the key", history{}.op(0, 1, 2, "set", "K", "y", ok()).op(0, 3, 8, "delete", "K", "", ok()).op(1, 4, 5, "set", "K", "b", ok()).op(2, 6, 9, "add", "K", "c", ok()).op(0, 10, 11, "resolve", "", "r", linearOutput{Conflicts: map[string][]string{"K": {deleted, "c"}}}), false},
		{"a missed add does not overwrite a conflict whose branches hold the key", history{}.op(0, 1, 2, "set", "K", "y", ok()).op(0, 3, 8, "set", "K", "a", ok()).op(1, 4, 5, "set", "K", "b", ok()).op(2, 6, 9, "add", "K", "c", ok()).op(1, 10, 11, "read", "", "", read(map[string]string{"K": "c"})), false},
		{"a missed write to an older value than the base keeps the conflict", history{}.op(0, 1, 2, "set", "K", "y", ok()).op(0, 3, 8, "set", "K", "a", ok()).op(1, 4, 5, "set", "K", "b", ok()).op(2, 6, 9, "delete", "K", "", ok()).op(1, 10, 11, "read", "", "", read(map[string]string{"K": "b"})), false},
		{"a write escaping a compaction may bring back a value it could have read", history{}.op(0, 1, 2, "set", "J", "old", ok()).op(1, 3, 8, "set", "K", "w", ok()).escaping().op(0, 4, 5, "set", "J", "new", ok()).op(0, 9, 10, "resolve", "", "r", linearOutput{Conflicts: map[string][]string{"J": {"new", "old"}}}), true},
		{"a write escaping a compaction brings back no value replaced before it started", history{}.op(0, 1, 2, "set", "J", "old", ok()).op(0, 3, 4, "set", "J", "new", ok()).op(1, 5, 8, "set", "K", "w", ok()).escaping().op(0, 9, 10, "resolve", "", "r", linearOutput{Conflicts: map[string][]string{"J": {"new", "old"}}}), false},
		{"a write racing a failed compaction brings back no value", history{}.op(0, 1, 2, "set", "J", "old", ok()).op(1, 3, 8, "set", "K", "w", ok()).racing().op(0, 4, 5, "set", "J", "new", ok()).op(0, 9, 10, "resolve", "", "r", linearOutput{Conflicts: map[string][]string{"J": {"new", "old"}}}), false},
		{"exhausted retries write nothing", history{}.op(0, 1, 2, "set", "K", "a", code(apperr.CodeConflict)).op(1, 3, 4, "read", "", "", read(map[string]string{})), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := porcupine.CheckOperations(linearModel(), tc.h); got != tc.want {
				t.Fatalf("linearizable = %v, want %v", got, tc.want)
			}
		})
	}
}

// Device 0 compacts while the other device's sessions run. Seed 1009 strands
// a write below a floor (it kills accept-stranded-write), seed 1158 has the
// compaction delete what a late write was built on (delete-under-late-write),
// and every seed kills set-aside-escaped-write. No schedule has a stale
// listing, so no write may escape the compaction: the conflicts an escaped
// write leaves would hide the bugs these seeds found. A change to the
// compactor's or the session's storage calls moves the schedules (seed 1013
// had stopped stranding a write on main by e5fb8a0), so check that the
// mutants these seeds kill still die. Since compactions delete what the one
// before them removed, seeds 1227 (accept-stranded-write) and 1663
// (delete-under-late-write) are the ones that still strand a write.
func TestLinearizableCompactionRace(t *testing.T) { //nolint:tparallel // its worlds run one after another: CI lanes own parallelism and -failfast stops before the next one
	t.Parallel()
	// 1003 and 1013 catch a compaction that deletes under a late write
	// (delete-under-late-write) now that key bundles change the schedules.
	for _, seed := range []uint64{1003, 1009, 1013, 1158, 1196, 1227, 1663} {
		t.Run(fmt.Sprintf("seed-%d", seed), func(t *testing.T) {
			c := GenerateLinearizable(seed, 2, 4)
			c.Settled = true
			exercise(t, seed, Plan{Devices: 2, Linearizable: &c})
		})
	}
}

// Four and five devices fork the default environment while device 0's
// compactions fail on sibling heads, which strands writes below the floor of
// a compaction that deleted nothing. Seed 1015 (five devices) had the writer
// write its change again over a conflict other devices had already seen, so
// the conflict vanished unresolved (overwrite-seen-stranded); seed 1094 (four
// devices) had it report a write whose revision readers merge as failed
// (fail-committed-write). Seed 1182 (five devices) strands a delete on the
// writer's last attempt: the compaction fails, readers merge the revision
// whose history is still there, and the write reported a conflict; now
// that compactions delete late no schedule reaches that, and
// TestAGivenUpWriteFailsOnlyWhenNothingOfItIsKept guards it. Seeds 1378 and 1511 (five devices) land a
// write that a compaction's listing missed: deleting its merge base at once
// showed other devices a conflict for a moment (delete-removed-at-once).
// Seeds 1474 and 1264 (three devices) have one head delete a variable and set
// it again while another only deleted it: whether readers saw a conflict
// depended on which merges sat between the heads (keep-taken-in-conflicts);
// seed 1273 (three devices) has such a pair under a criss-cross merge base.
// Seeds 1443 and 1492 (four devices) strand writes now that compactions
// delete late (overwrite-seen-stranded).
func TestLinearizableManyDevices(t *testing.T) { //nolint:tparallel // its worlds run one after another: CI lanes own parallelism and -failfast stops before the next one
	t.Parallel()
	for _, tc := range []struct {
		seed    uint64
		devices int
	}{{1015, 5}, {1094, 4}, {1081, 3}, {1182, 5}, {1378, 5}, {1511, 5}, {1474, 3}, {1264, 3}, {1273, 3}, {1443, 4}, {1492, 4}} {
		t.Run(fmt.Sprintf("devices-%d/seed-%d", tc.devices, tc.seed), func(t *testing.T) {
			exercise(t, tc.seed, Plan{Devices: tc.devices, Linearizable: new(GenerateLinearizable(tc.seed, tc.devices, 4))})
		})
	}
}
