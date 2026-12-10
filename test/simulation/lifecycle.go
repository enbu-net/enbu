package simulation

import (
	"context"
	"fmt"
	"math/rand/v2"
	"slices"
	"sync"
	"time"

	"github.com/anishathalye/porcupine"
	"github.com/enbu-net/enbu/app"
)

// LifecycleCase checks environments that come and go under concurrent
// writers: while every device sets, deletes and reads variables of the
// environments named "a" and "b", device 0 creates, deletes and renames them.
// Each name stands for whatever environment carries it at the time, so a
// write that addresses a name lands in the environment it named when the
// write began, and a read sees the one named so when it ran. Between rounds
// device 0 resolves every environment alone.
type LifecycleCase struct {
	Rounds [][][]LifecycleOp
	Hold   []string
}

// LifecycleOp is one call. Kind is "set", "delete" or "read" for variables,
// or "create", "drop", "purge" or "rename" (to To) for the environment Env.
type LifecycleOp struct {
	Kind, Env, Key, Value string
	To                    string `json:",omitempty"`
	// Method, Fault and At are a transient storage fault armed while the
	// operation runs, as in ProtocolOp.
	Method string `json:",omitempty"`
	Fault  string `json:",omitempty"`
	At     int    `json:",omitempty"`
}

// The names lifecycle cases use. Device 0 works in "default", which it
// never touches here, so it may delete either name.
var lifecycleNames = []string{"a", "b"}

var lifecycleKinds = []string{"set", "set", "delete", "read", "read"}

// GenerateLifecycle draws a case of `rounds` rounds for `devices` devices.
func GenerateLifecycle(seed uint64, devices, rounds int) LifecycleCase {
	r := rand.New(rand.NewPCG(seed, 0x4c494645))
	return generateLifecycle(r, devices, rounds, lifecycleOdds{
		admin: func() bool { return r.IntN(2) == 0 },
		kind:  func() string { return []string{"create", "drop", "rename", "purge"}[r.IntN(4)] },
		fault: func() bool { return r.IntN(5) == 0 },
	})
}

// lifecycleOdds decides, for each operation of a case, whether device 0
// changes an environment instead of using one, which change, and whether
// the operation meets a transient storage fault.
type lifecycleOdds struct {
	admin func() bool
	kind  func() string
	fault func() bool
}

func generateLifecycle(r *rand.Rand, devices, rounds int, odds lifecycleOdds) LifecycleCase {
	name := func() string { return lifecycleNames[r.IntN(len(lifecycleNames))] }
	var c LifecycleCase
	for round := range rounds {
		sessions := make([][]LifecycleOp, devices)
		for d := range sessions {
			for i, n := 0, 1+r.IntN(3); i < n; i++ {
				op := LifecycleOp{Kind: lifecycleKinds[r.IntN(len(lifecycleKinds))], Env: name(), Key: fmt.Sprintf("K%d", r.IntN(2)), Value: fmt.Sprintf("r%d-d%d-%d", round, d, i)}
				if d == 0 && odds.admin() {
					op = LifecycleOp{Kind: odds.kind(), Env: name()}
					if op.Kind == "rename" {
						op.To = lifecycleNames[0]
						if op.Env == op.To {
							op.To = lifecycleNames[1]
						}
					}
				}
				if odds.fault() {
					f := protocolFaults[r.IntN(len(protocolFaults))]
					op.Method, op.Fault, op.At = f.Method, f.Mode, 1+r.IntN(4)
				}
				sessions[d] = append(sessions[d], op)
			}
		}
		c.Rounds = append(c.Rounds, sessions)
		c.Hold = append(c.Hold, []string{"", "publish"}[r.IntN(2)])
	}
	return c
}

// LifecycleSessions runs c and fails with a Violation when the history has
// no linearization under lifecycleModel.
func (w *World) LifecycleSessions(ctx context.Context, c LifecycleCase) error {
	ctx = w.serialReads(ctx)
	if len(c.Hold) != len(c.Rounds) {
		return fmt.Errorf("lifecycle case has %d rounds and %d holds", len(c.Rounds), len(c.Hold))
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
	record := func(client int, op LifecycleOp, barrier bool) (linearOutput, error) {
		call := tick()
		out := w.lifecycleCall(ctx, client, op)
		mu.Lock()
		now++
		history = append(history, porcupine.Operation{ClientId: client, Input: lifecycleInput{LifecycleOp: op, Call: call, Return: now, Barrier: barrier}, Call: call, Output: out, Return: now})
		mu.Unlock()
		return out, w.Tape.Observe("lifecycle-op", []any{client, op}, out)
	}
	start := []LifecycleOp{{Kind: "create", Env: "a"}, {Kind: "set", Env: "a", Key: "K0", Value: "initial"}, {Kind: "set", Env: "a", Key: "K1", Value: "initial"}}
	for _, op := range start {
		out, err := record(0, op, true)
		if err != nil {
			return err
		}
		if out.Code != "" {
			return fmt.Errorf("%s %s before the sessions failed: %s", op.Kind, op.Env, out.Code)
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
					if _, err := record(device, op, false); err != nil {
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
		for _, name := range lifecycleNames {
			if _, err := record(0, LifecycleOp{Kind: "resolve", Env: name, Value: fmt.Sprintf("resolved-%d", round)}, true); err != nil {
				return err
			}
		}
	}
	for d := range w.Devices {
		for _, name := range lifecycleNames {
			if _, err := record(d, LifecycleOp{Kind: "read", Env: name}, true); err != nil {
				return err
			}
		}
	}
	return w.checkLifecycle(history)
}

// lifecycleCall runs op on device and reduces the result to what the model
// checks.
func (w *World) lifecycleCall(ctx context.Context, device int, op LifecycleOp) (out linearOutput) {
	d := w.Devices[device]
	a := d.App
	var err error
	if op.Fault != "" {
		d.Store.Arm(Fault{Method: op.Method, At: op.At, Mode: op.Fault})
		defer func() {
			// A fault that met the call leaves its outcome open, unless
			// the app answered with a decision of its own.
			if d.Store.faultHits > 0 && interrupted(out.Code) {
				out = linearOutput{Code: "crash", Conflicts: out.Conflicts}
			}
			d.Store.Arm(Fault{})
		}()
	}
	switch op.Kind {
	case "set":
		_, err = a.ImportVariables(ctx, app.Env(op.Env), map[string]string{op.Key: op.Value}, true)
	case "delete":
		err = a.DeleteVariable(ctx, app.Env(op.Env), "", op.Key)
	case "read":
		out.Values, err = a.ListVariables(ctx, op.Env, "")
		if err == nil && out.Values == nil {
			out.Values = map[string]string{}
		}
	case "create":
		// Creating switches to the new environment, also when it fails
		// after publishing; device 0 stays in "default" so it may delete
		// this one later.
		err = a.CreateEnvironment(ctx, op.Env)
		hit := d.Store.faultHits > 0
		d.Store.Arm(Fault{})
		if e := a.SwitchEnvironment(ctx, "default"); e != nil {
			return linearOutput{Code: "switching back: " + ErrorCode(e)}
		}
		if hit {
			d.Store.faultHits = 1
		}
	case "drop":
		_, err = a.DeleteEnvironment(ctx, op.Env, false)
	case "purge":
		_, err = a.DeleteEnvironment(ctx, op.Env, true)
	case "rename":
		err = a.RenameEnvironment(ctx, op.Env, op.To)
	case "resolve":
		out, err = resolveAll(ctx, a, op.Env, op.Value)
	default:
		err = fmt.Errorf("unknown lifecycle operation %q", op.Kind)
	}
	out.Code = ErrorCode(err)
	return out
}

// resolveAll resolves every conflict of env to value and reports the
// candidates it saw.
func resolveAll(ctx context.Context, a *app.App, env, value string) (linearOutput, error) {
	var out linearOutput
	set, err := a.ListConflicts(ctx, env)
	if err != nil || len(set.Conflicts) == 0 {
		return out, err
	}
	out.Conflicts = map[string][]string{}
	choices := make([]app.ConflictChoice, 0, len(set.Conflicts))
	for _, conflict := range set.Conflicts {
		candidates := make([]string, 0, len(conflict.Candidates))
		for _, candidate := range conflict.Candidates {
			if candidate.Deleted {
				candidates = append(candidates, deleted)
			} else {
				candidates = append(candidates, candidate.Value)
			}
		}
		slices.Sort(candidates)
		out.Conflicts[conflict.Key] = candidates
		choices = append(choices, app.ConflictChoice{Key: conflict.Key, Value: value})
	}
	return out, a.ResolveConflicts(ctx, env, set.Heads, choices)
}

func (w *World) checkLifecycle(history []porcupine.Operation) error {
	model := lifecycleModel()
	result, info := porcupine.CheckOperationsVerbose(model, history, time.Minute)
	if err := w.Tape.Observe("lifecycle-check", len(history), string(result)); err != nil {
		return err
	}
	switch result {
	case porcupine.Ok:
		return nil
	case porcupine.Illegal:
		detail := fmt.Errorf("history of %d operations has no linearization%s", len(history), stuck(model, history, info))
		if path, err := saveVisualization(model, info, w.Tape.Recording.Seed); err == nil {
			detail = fmt.Errorf("%w; visualization: %s", detail, path)
		}
		if path, err := saveHistory(model, history, w.Tape.Recording.Seed); err == nil {
			detail = fmt.Errorf("%w; history: %s", detail, path)
		}
		return &Violation{Kind: "linearizability/lifecycle", Detail: detail}
	default:
		err := fmt.Errorf("lifecycle check of %d operations did not finish", len(history))
		if path, e := saveHistory(model, history, w.Tape.Recording.Seed); e == nil {
			err = fmt.Errorf("%w; history: %s", err, path)
		}
		return err
	}
}
