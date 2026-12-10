package simulation

import (
	"cmp"
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/anishathalye/porcupine"
	"github.com/enbu-net/enbu/app"
)

// LinearizableCase runs rounds of concurrent sessions, one per device, and
// checks the recorded history of the default environment with Porcupine
// against linearModel. Between rounds device 0 resolves any conflict, so each
// round starts from a readable environment.
type LinearizableCase struct {
	// Rounds[r][d] is the sequence device d runs in round r.
	Rounds [][][]LinearOp
	// Hold is the boundary the scheduler defers while another actor can reach
	// it ("publish" forces forks; empty schedules freely).
	Hold []string
	// Compact[r] has device 0, the founding admin, compact the history to one
	// revision after round r is resolved. A "compact" operation in a round
	// races the other sessions instead.
	Compact []bool
	// Settled checks the history without letting any write escape a
	// compaction, for schedules whose listings are never stale: there a
	// writer sees the record or the compaction sees the write.
	Settled bool
}

// LinearOp is one application call in a session.
type LinearOp struct {
	Kind, Key, Value string
}

var linearKinds = []string{"set", "set", "add", "edit", "edit", "delete", "read", "read", "sync"}

// GenerateLinearizable draws a case of `rounds` rounds for `devices` actors.
func GenerateLinearizable(seed uint64, devices, rounds int) LinearizableCase {
	r := rand.New(rand.NewPCG(seed, 0x4c494e))
	c := LinearizableCase{}
	for round := range rounds {
		sessions := make([][]LinearOp, devices)
		for d := range sessions {
			for i, n := 0, 1+r.IntN(3); i < n; i++ {
				kind := linearKinds[r.IntN(len(linearKinds))]
				sessions[d] = append(sessions[d], LinearOp{Kind: kind, Key: fmt.Sprintf("K%d", r.IntN(2)), Value: fmt.Sprintf("r%d-d%d-%d", round, d, i)})
			}
		}
		if r.IntN(2) == 0 {
			at := r.IntN(len(sessions[0]) + 1)
			sessions[0] = slices.Insert(sessions[0], at, LinearOp{Kind: "compact"})
		}
		c.Rounds = append(c.Rounds, sessions)
		hold := ""
		if r.IntN(2) == 0 {
			hold = "publish"
		}
		c.Hold = append(c.Hold, hold)
		c.Compact = append(c.Compact, r.IntN(2) == 0)
	}
	return c
}

// linearInput and linearOutput are what Porcupine sees of one call. Call and
// Return are repeated in the input because the model needs them to tell a
// fork between overlapping writers from a lost head.
type linearInput struct {
	LinearOp
	Call, Return int64
	// Racing is set for an operation that overlaps another device's
	// compaction, Escaping when that compaction deleted what it removes.
	Racing, Escaping bool
	// Barrier is set for an operation that runs alone: every later
	// operation starts after it returns.
	Barrier bool
}

type linearOutput struct {
	Code      string
	Values    map[string]string   // read
	Conflicts map[string][]string // resolve: the candidates it saw
}

// deleted marks a deletion among conflict candidates.
const deleted = "\x00deleted"

// LinearizableSessions runs c and fails with a Violation when the history has
// no linearization under linearModel.
func (w *World) LinearizableSessions(ctx context.Context, c LinearizableCase) error {
	ctx = w.serialReads(ctx)
	if len(c.Hold) != len(c.Rounds) || len(c.Compact) != len(c.Rounds) {
		return fmt.Errorf("linearizable case has %d rounds, %d holds and %d compactions", len(c.Rounds), len(c.Hold), len(c.Compact))
	}
	var history []porcupine.Operation
	var now int64
	// The scheduler runs one actor at a time, but a canceled batch can release
	// several at once.
	var mu sync.Mutex
	tick := func() int64 {
		mu.Lock()
		defer mu.Unlock()
		now++
		return now
	}
	record := func(client int, op LinearOp, barrier bool, run func() linearOutput) error {
		call := tick()
		out := run()
		mu.Lock()
		now++
		history = append(history, porcupine.Operation{ClientId: client, Input: linearInput{LinearOp: op, Call: call, Return: now, Barrier: barrier}, Call: call, Output: out, Return: now})
		mu.Unlock()
		return w.Tape.Observe("linearizable-op", []any{client, op}, out)
	}
	sequential := func(device int, op LinearOp) (linearOutput, error) {
		var out linearOutput
		err := record(device, op, true, func() linearOutput { out = w.linearCall(ctx, device, op); return out })
		return out, err
	}
	// Edits need an existing revision; start from one known state.
	for _, key := range []string{"K0", "K1"} {
		out, err := sequential(0, LinearOp{Kind: "set", Key: key, Value: "initial"})
		if err != nil {
			return err
		}
		if out.Code != "" {
			return fmt.Errorf("setting %s before the sessions failed: %s", key, out.Code)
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
					if err := record(device, op, false, func() linearOutput { return w.linearCall(ctx, device, op) }); err != nil {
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
		if _, err := sequential(0, LinearOp{Kind: "resolve", Value: fmt.Sprintf("resolved-%d", round)}); err != nil {
			return err
		}
		if c.Compact[round] {
			if _, err := sequential(0, LinearOp{Kind: "compact"}); err != nil {
				return err
			}
		}
	}
	final := map[string]string{}
	for d := range w.Devices {
		out, err := sequential(d, LinearOp{Kind: "read"})
		if err != nil {
			return err
		}
		if d == 0 {
			final = out.Values
		}
	}
	markRacing(history, !c.Settled)
	if err := w.checkLinearizable(history); err != nil {
		return err
	}
	if final == nil {
		final = map[string]string{}
	}
	w.Model["default"] = final
	return w.Check(ctx, "default")
}

// markRacing sets Racing on every operation that overlaps another client's
// compaction, and Escaping when that compaction succeeded: one that failed
// still published its records, but deleted nothing.
func markRacing(history []porcupine.Operation, escaping bool) {
	for i, op := range history {
		in := op.Input.(linearInput)
		for _, c := range history {
			if c.ClientId != op.ClientId && c.Input.(linearInput).Kind == "compact" && c.Call < op.Return && op.Call < c.Return {
				in.Racing = true
				in.Escaping = in.Escaping || escaping && c.Output.(linearOutput).Code == ""
			}
		}
		history[i].Input = in
	}
}

// linearCall runs op on device and reduces the result to what the model checks.
func (w *World) linearCall(ctx context.Context, device int, op LinearOp) linearOutput {
	a := w.Devices[device].App
	var out linearOutput
	var err error
	switch op.Kind {
	case "set":
		_, err = a.ImportVariables(ctx, app.Env("default"), map[string]string{op.Key: op.Value}, true)
	case "add":
		err = a.AddVariable(ctx, app.Env("default"), "", op.Key, op.Value)
	case "edit":
		err = a.EditVariable(ctx, app.Env("default"), "", op.Key, op.Value)
	case "delete":
		err = a.DeleteVariable(ctx, app.Env("default"), "", op.Key)
	case "sync":
		err = app.SyncEnvironment(ctx, a, "default")
	case "compact":
		_, err = a.CompactHistory(ctx, "default", 1)
	case "read":
		out.Values, err = a.ListVariables(ctx, "default", "")
	case "resolve":
		var set *app.ConflictSet
		set, err = a.ListConflicts(ctx, "default")
		if err == nil && len(set.Conflicts) > 0 {
			out.Conflicts = map[string][]string{}
			choices := make([]app.ConflictChoice, 0, len(set.Conflicts))
			for _, conflict := range set.Conflicts {
				var candidates []string
				for _, candidate := range conflict.Candidates {
					if candidate.Deleted {
						candidates = append(candidates, deleted)
					} else {
						candidates = append(candidates, candidate.Value)
					}
				}
				sort.Strings(candidates)
				out.Conflicts[conflict.Key] = candidates
				choices = append(choices, app.ConflictChoice{Key: conflict.Key, Value: op.Value})
			}
			err = a.ResolveConflicts(ctx, "default", set.Heads, choices)
		}
	default:
		err = fmt.Errorf("unknown linearizable operation %q", op.Kind)
	}
	out.Code = ErrorCode(err)
	return out
}

func (w *World) checkLinearizable(history []porcupine.Operation) error {
	model := linearModel()
	result, info := porcupine.CheckOperationsVerbose(model, history, time.Minute)
	if err := w.Tape.Observe("linearizable-check", len(history), string(result)); err != nil {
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
		return &Violation{Kind: "linearizability/default", Detail: detail}
	default:
		err := fmt.Errorf("linearizability check of %d operations did not finish", len(history))
		if path, e := saveHistory(model, history, w.Tape.Recording.Seed); e == nil {
			err = fmt.Errorf("%w; history: %s", err, path)
		}
		return err
	}
}

// stuck names the earliest operation the longest partial linearization left
// out, which is where to start reading the visualization.
func stuck(model porcupine.Model, history []porcupine.Operation, info porcupine.LinearizationInfo) string {
	var longest []porcupine.Operation
	for _, partition := range info.PartialLinearizationsOperations() {
		for _, partial := range partition {
			if len(partial) > len(longest) {
				longest = partial
			}
		}
	}
	included := map[int64]bool{}
	for _, op := range longest {
		included[op.Call] = true
	}
	var first *porcupine.Operation
	for i, op := range history {
		if !included[op.Call] && (first == nil || op.Call < first.Call) {
			first = &history[i]
		}
	}
	if first == nil {
		return ""
	}
	return fmt.Sprintf(" (linearized %d; first left out: device %d %s)", len(longest), first.ClientId, model.DescribeOperation(first.Input, first.Output))
}

// saveHistory writes the operations in call order, one per line, which is
// easier to diff and to quote than the visualization.
func saveHistory(model porcupine.Model, history []porcupine.Operation, seed uint64) (string, error) {
	dir, err := artifactDir()
	if err != nil {
		return "", err
	}
	ordered := slices.Clone(history)
	slices.SortFunc(ordered, func(a, b porcupine.Operation) int { return cmp.Compare(a.Call, b.Call) })
	var b strings.Builder
	for _, op := range ordered {
		fmt.Fprintf(&b, "[%d,%d] device %d: %s\n", op.Call, op.Return, op.ClientId, model.DescribeOperation(op.Input, op.Output))
	}
	path := filepath.Join(dir, fmt.Sprintf("%d-linearizability.txt", seed))
	return path, os.WriteFile(path, []byte(b.String()), 0600)
}

func artifactDir() (string, error) {
	dir := os.Getenv("ENBU_SIM_ARTIFACTS")
	if dir == "" {
		dir = filepath.Join(os.TempDir(), "enbu-simulation-failures")
	}
	return dir, os.MkdirAll(dir, 0700)
}

func saveVisualization(model porcupine.Model, info porcupine.LinearizationInfo, seed uint64) (string, error) {
	dir, err := artifactDir()
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, fmt.Sprintf("%d-linearizability.html", seed))
	return path, porcupine.VisualizePath(model, info, path)
}
