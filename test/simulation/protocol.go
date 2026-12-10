package simulation

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"sync"
	"time"

	"github.com/anishathalye/porcupine"
	"github.com/enbu-net/enbu/pkg/apperr"
)

// ProtocolCase widens the linearizability check from the secrets of one
// environment to the workspace: two environments, the open "default" and the
// restricted "vault", files beside variables, role changes and removals by
// one or two admins, and devices that restart or crash mid-write. Rounds run
// concurrent sessions, one per device; between rounds device 0, the founding
// admin, resolves both environments alone.
type ProtocolCase struct {
	// Admins is 1, or 2 when device 1 is an admin too, so two admins can
	// change the Control at once and fork it.
	Admins int
	Rounds [][][]ProtocolOp
	Hold   []string
}

// ProtocolOp is one call in a session. Target is the device a role change or
// removal is about, Role "member" (the workspace), "viewer" or "editor" (of
// the vault). Fault is the storage fault a crash arms for its write; on any
// other operation, it is the mode of a transient fault armed at the At-th
// call of Method while the operation runs.
type ProtocolOp struct {
	Kind, Env, Key, Value string
	Target                int
	Role, Fault           string
	Method                string `json:",omitempty"`
	At                    int    `json:",omitempty"`
}

// protocolFaults are the transient faults an operation may meet, by storage
// method: the network failing before a call or losing its reply, an object
// missing or damaged for one fetch, a payload cut short. Each leaves storage
// as it was, or as the call left it, for the next call.
var protocolFaults = []Fault{
	{Method: "publish", Mode: "before"}, {Method: "publish", Mode: "after"},
	{Method: "publish-keys", Mode: "before"}, {Method: "publish-keys", Mode: "after"},
	{Method: "head", Mode: "before"}, {Method: "head", Mode: "missing"}, {Method: "head", Mode: "corrupt"},
	{Method: "blob", Mode: "before"}, {Method: "blob", Mode: "missing"}, {Method: "blob", Mode: "corrupt"}, {Method: "blob", Mode: "short"},
	{Method: "discover", Mode: "before"}, {Method: "scopes", Mode: "before"},
	{Method: "delete", Mode: "before"}, {Method: "delete", Mode: "after"},
}

// withFault is op meeting a transient fault drawn from r.
func withFault(r *rand.Rand, op ProtocolOp) ProtocolOp {
	f := protocolFaults[r.IntN(len(protocolFaults))]
	op.Method, op.Fault, op.At = f.Method, f.Mode, 1+r.IntN(4)
	return op
}

// The protocol environments: everyone may use the default one; the vault is
// restricted, so only its viewers read it and its editors write it.
const (
	defaultEnv = "default"
	vaultEnv   = "vault"
	// fileKey is the model key of the file at path f0.txt: K0 in a .env is
	// a variable, file:f0 a file of its own.
	fileModelPrefix = "file:"
)

// maxProtocolMoves keeps the moves of a case under the follows one operation
// makes (the app's maxStorageHops), so a device that slept through every
// move still catches up in one.
const maxProtocolMoves = 3

var protocolKinds = []string{"set", "set", "delete", "file", "file", "unfile", "read", "read"}

// GenerateProtocol draws a case of `rounds` rounds for `devices` devices.
func GenerateProtocol(seed uint64, devices, rounds int) ProtocolCase {
	r := rand.New(rand.NewPCG(seed, 0x50524f54))
	twoAdmins := devices >= 3 && r.IntN(2) == 0
	return generateProtocol(r, devices, rounds, twoAdmins, func() int { return r.IntN(protocolDraws) })
}

// protocolDraws is how many ways an operation of a session can go: see the
// cases of generateProtocol.
const protocolDraws = 15

// generateProtocol draws a case from r, with two admins when twoAdmins
// (only with three devices or more), and each operation going the way draw
// picks (0 to protocolDraws-1).
func generateProtocol(r *rand.Rand, devices, rounds int, twoAdmins bool, draw func() int) ProtocolCase {
	c := ProtocolCase{Admins: 1}
	if twoAdmins {
		c.Admins = 2
	}
	env := func() string {
		if r.IntN(3) == 0 {
			return vaultEnv
		}
		return defaultEnv
	}
	// removed is the round each removed device was removed in, asked the
	// round it asked to join again in: an admin approves it only in a later
	// round.
	removed, asked := map[int]int{}, map[int]int{}
	moves := 0
	for round := range rounds {
		sessions := make([][]ProtocolOp, devices)
		for d := range sessions {
			for i, n := 0, 1+r.IntN(3); i < n; i++ {
				value := fmt.Sprintf("r%d-d%d-%d", round, d, i)
				op := ProtocolOp{Kind: protocolKinds[r.IntN(len(protocolKinds))], Env: env(), Key: fmt.Sprintf("K%d", r.IntN(2)), Value: value}
				if op.Kind == "file" || op.Kind == "unfile" {
					op.Key = fmt.Sprintf("f%d", r.IntN(2))
				}
				switch x := draw(); {
				case x >= 12 && x <= 13:
					// Anyone may meet a fault; an admin also in a role
					// change, the others in one they may not make.
					if x == 13 && devices > 1 {
						target := r.IntN(devices)
						op = ProtocolOp{Kind: []string{"grant", "revoke"}[r.IntN(2)], Target: target, Role: []string{"member", "viewer", "editor"}[r.IntN(3)]}
						if d < c.Admins && target < c.Admins {
							op.Target = c.Admins + r.IntN(devices-c.Admins)
						}
						if _, gone := removed[op.Target]; d < c.Admins && (gone || op.Target == d) {
							op = ProtocolOp{Kind: "read", Env: env()}
						}
					}
					op = withFault(r, op)
				case x == 14 && d < c.Admins:
					op = ProtocolOp{Kind: "compact", Env: env()}
				case x < 7 && i == 0 && removedBefore(removed, d, round) && asked[d] <= removed[d]:
					// A removed device asks to join again.
					op = ProtocolOp{Kind: "request"}
					asked[d] = round
				case x == 0:
					op = ProtocolOp{Kind: "restart"}
				case x == 1:
					op.Kind, op.Fault = "crash", []string{"crash-before", "crash-after"}[r.IntN(2)]
				case x <= 4 && d < c.Admins && devices > c.Admins:
					// Admins change the roles of the other devices; they never
					// remove or demote each other, which would discard the
					// branch of a concurrent change of the demoted one.
					target := c.Admins + r.IntN(devices-c.Admins)
					for t := c.Admins; t < devices; t++ {
						if removedBefore(removed, t, round) && asked[t] > removed[t] && asked[t] < round {
							// Admins look at the join requests first.
							target = t
						}
					}
					at, gone := removed[target]
					switch y := r.IntN(10); {
					case y < 4 && gone && at < round && asked[target] > at && asked[target] < round:
						// A removed device asked to join again: approving
						// its new request readmits it.
						op = ProtocolOp{Kind: "approve", Target: target}
						delete(removed, target)
						delete(asked, target)
					case y == 0 && !gone && len(removed) < devices-c.Admins-1:
						op = ProtocolOp{Kind: "remove", Target: target}
						removed[target] = round
					case y < 5:
						op = ProtocolOp{Kind: []string{"grant", "revoke"}[r.IntN(2)], Target: target, Role: "member"}
					default:
						op = ProtocolOp{Kind: []string{"grant", "revoke"}[r.IntN(2)], Target: target, Role: []string{"viewer", "editor"}[r.IntN(2)]}
					}
				case x == 5 && d == 0:
					op = ProtocolOp{Kind: "compact", Env: env()}
				case x == 6 && d == 0 && moves < maxProtocolMoves:
					// The founder moves the workspace while the team works.
					// Or founds it again there (RefoundWorkspace), carrying
					// the current content of every environment.
					op = ProtocolOp{Kind: []string{"migrate", "refound"}[r.IntN(2)], Value: fmt.Sprintf("oci://simulation.invalid/moved-%d-%d", round, i)}
					moves++
				}
				sessions[d] = append(sessions[d], op)
			}
		}
		c.Rounds = append(c.Rounds, sessions)
		hold := ""
		if r.IntN(2) == 0 {
			hold = "publish"
		}
		c.Hold = append(c.Hold, hold)
	}
	return c
}

// ProtocolSessions runs c and checks the recorded history with Porcupine
// against protocolModel, then that no device the final Control keeps out of
// an environment can decrypt what was written to it last.
func (w *World) ProtocolSessions(ctx context.Context, c ProtocolCase) error {
	ctx = w.serialReads(ctx)
	if len(c.Hold) != len(c.Rounds) {
		return fmt.Errorf("protocol case has %d rounds and %d holds", len(c.Rounds), len(c.Hold))
	}
	if c.Admins < 1 || c.Admins > 2 || c.Admins >= len(w.Devices) {
		return fmt.Errorf("protocol case has %d admins for %d devices", c.Admins, len(w.Devices))
	}
	if c.moves() {
		w.RouteStorage()
	}
	founder := w.Devices[0].App
	if err := founder.CreateEnvironment(ctx, vaultEnv); err != nil {
		return err
	}
	if err := w.Share(0); err != nil {
		return err
	}
	if err := founder.RestrictEnvironment(ctx, vaultEnv, true); err != nil {
		return err
	}
	init := protocolState{Envs: map[string]linearState{defaultEnv: {}, vaultEnv: {}}, Roles: map[int][]string{}}
	for d := range w.Devices {
		init.Roles[d] = []string{"member"}
	}
	init.Roles[0] = []string{"editor", "member"}
	if c.Admins == 2 {
		if err := founder.SetRole(ctx, w.Devices[1].ID, "admin", "", true); err != nil {
			return err
		}
	}
	var history []porcupine.Operation
	var now int64
	var mu sync.Mutex
	tick := func() int64 {
		mu.Lock()
		defer mu.Unlock()
		now++
		return now
	}
	record := func(client int, op ProtocolOp, barrier bool) error {
		call := tick()
		out := w.protocolCall(ctx, client, op)
		mu.Lock()
		now++
		history = append(history, porcupine.Operation{ClientId: client, Input: protocolInput{ProtocolOp: op, Client: client, Call: call, Return: now, Barrier: barrier}, Call: call, Output: out, Return: now})
		mu.Unlock()
		return w.Tape.Observe("protocol-op", []any{client, op}, out)
	}
	for _, env := range []string{defaultEnv, vaultEnv} {
		for _, key := range []string{"K0", "K1"} {
			if err := record(0, ProtocolOp{Kind: "set", Env: env, Key: key, Value: "initial"}, true); err != nil {
				return err
			}
		}
	}
	for round, sessions := range c.Rounds {
		for _, session := range sessions {
			for _, op := range session {
				if (op.Kind == "grant" || op.Kind == "revoke" || op.Kind == "remove" || op.Kind == "approve") && (op.Target < 0 || op.Target >= len(w.Devices)) {
					return fmt.Errorf("round %d: %s targets device %d of %d", round, op.Kind, op.Target, len(w.Devices))
				}
			}
		}
	}
	for round, sessions := range c.Rounds {
		if len(sessions) > len(w.Devices) {
			return fmt.Errorf("round %d has %d sessions for %d devices", round, len(sessions), len(w.Devices))
		}
		devices := make([]int, len(sessions))
		jobs := make([]func(int) error, len(sessions))
		for d, session := range sessions {
			devices[d] = d
			jobs[d] = func(device int) error {
				for _, op := range session {
					if err := record(device, op, false); err != nil {
						return err
					}
				}
				return nil
			}
		}
		results, err := w.runDeviceBatch(ctx, c.Hold[round], devices, jobs)
		if err != nil {
			return err
		}
		for _, err := range results {
			if err != nil {
				return err
			}
		}
		for _, env := range []string{defaultEnv, vaultEnv} {
			if err := record(0, ProtocolOp{Kind: "resolve", Env: env, Value: fmt.Sprintf("resolved-%d", round)}, true); err != nil {
				return err
			}
		}
	}
	// A last write to each environment, after every change of access, so
	// the oracle below can tell whether a device kept out may decrypt it.
	for _, env := range []string{defaultEnv, vaultEnv} {
		if err := record(0, ProtocolOp{Kind: "set", Env: env, Key: "K0", Value: "sealed"}, true); err != nil {
			return err
		}
		if code := history[len(history)-1].Output.(linearOutput).Code; code != "" {
			return fmt.Errorf("sealing %s: %s", env, code)
		}
	}
	for d := range w.Devices {
		for _, env := range []string{defaultEnv, vaultEnv} {
			if err := record(d, ProtocolOp{Kind: "read", Env: env}, true); err != nil {
				return err
			}
		}
	}
	markProtocol(history)
	model := protocolModel(c.Admins, init)
	result, info := porcupine.CheckOperationsVerbose(model, history, time.Minute)
	if err := w.Tape.Observe("protocol-check", len(history), string(result)); err != nil {
		return err
	}
	switch result {
	case porcupine.Ok:
	case porcupine.Illegal:
		detail := fmt.Errorf("history of %d operations has no linearization%s", len(history), stuck(model, history, info))
		if path, err := saveVisualization(model, info, w.Tape.Recording.Seed); err == nil {
			detail = fmt.Errorf("%w; visualization: %s", detail, path)
		}
		if path, err := saveHistory(model, history, w.Tape.Recording.Seed); err == nil {
			detail = fmt.Errorf("%w; history: %s", detail, path)
		}
		return &Violation{Kind: "linearizability/protocol", Detail: detail}
	default:
		err := fmt.Errorf("protocol linearizability check of %d operations did not finish", len(history))
		if path, e := saveHistory(model, history, w.Tape.Recording.Seed); e == nil {
			err = fmt.Errorf("%w; history: %s", err, path)
		}
		return err
	}
	if err := w.checkSealed(ctx); err != nil {
		if violation, ok := errors.AsType[*Violation](err); ok {
			if path, err := saveHistory(model, history, w.Tape.Recording.Seed); err == nil {
				violation.Detail = fmt.Errorf("%w; history: %s", violation.Detail, path)
			}
		}
		return err
	}
	return nil
}

// markProtocol sets Racing and Escaping as markRacing does, for compactions
// of the same environment, and Revoked on every write that overlaps a change
// taking its author's right to write that environment away.
func markProtocol(history []porcupine.Operation) {
	for i, op := range history {
		in := op.Input.(protocolInput)
		for _, c := range history {
			cin := c.Input.(protocolInput)
			if c.ClientId == op.ClientId || c.Call >= op.Return || op.Call >= c.Return {
				continue
			}
			if cin.Kind == "compact" && cin.Env == in.Env {
				in.Racing = true
				in.Escaping = in.Escaping || c.Output.(linearOutput).Code == ""
			}
			if cin.Target == op.ClientId && changedAccess(c.Output.(linearOutput).Code) && (cin.Kind == "remove" ||
				cin.Kind == "revoke" && (cin.Role == "member" && in.Env == defaultEnv || cin.Role == "editor" && in.Env == vaultEnv)) {
				in.Revoked = true
			}
			if cin.Target == op.ClientId && changedAccess(c.Output.(linearOutput).Code) &&
				(cin.Kind == "grant" && grantedEnv(cin.Role) == in.Env || cin.Kind == "approve" && in.Env == defaultEnv) {
				in.Granted = true
			}
		}
		history[i].Input = in
	}
}

// changedAccess reports whether a role change or removal that returned code
// may have published its Control.
func changedAccess(code string) bool {
	switch apperr.Code(code) {
	case "", apperr.CodeReencryptIncomplete, apperr.CodeRemovalWriteRace, apperr.CodeControlForked, "crash":
		return true
	}
	return false
}

// moves reports whether c moves the workspace to other storage.
func (c ProtocolCase) moves() bool {
	for _, sessions := range c.Rounds {
		for _, session := range sessions {
			if slices.ContainsFunc(session, func(op ProtocolOp) bool { return op.Kind == "migrate" || op.Kind == "refound" }) {
				return true
			}
		}
	}
	return false
}

// removedBefore reports whether device was removed in a round before round.
func removedBefore(removed map[int]int, device, round int) bool {
	at, gone := removed[device]
	return gone && at < round
}
