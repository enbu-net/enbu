package simulation

import (
	"fmt"
	"hash/fnv"
	"maps"
	"slices"
	"strings"

	"github.com/anishathalye/porcupine"
	"github.com/enbu-net/enbu/pkg/apperr"
)

// lifecycleInput is what Porcupine sees of one lifecycle call.
type lifecycleInput struct {
	LifecycleOp
	Call, Return int64
	Barrier      bool
}

// lifecycleState is every environment the case made, by the order it was
// created in, and which of them each name stands for now. An environment
// keeps its variables when it loses its name: a deletion only hides it.
type lifecycleState struct {
	Names map[string]int
	Envs  []linearState
	// Former are the environments a name stood for until a deletion or
	// rename that returned at Until: a call that began before then may have
	// found the environment by that name and write to it after.
	Former []formerName
}

// formerName is the environment Env, which Name stood for until Until.
type formerName struct {
	Name  string
	Env   int
	Until int64
}

func (s lifecycleState) String() string {
	var b strings.Builder
	for _, name := range slices.Sorted(maps.Keys(s.Names)) {
		fmt.Fprintf(&b, "%s=%d ", name, s.Names[name])
	}
	for i, env := range s.Envs {
		fmt.Fprintf(&b, "| %d: %s ", i, env.String())
	}
	for _, f := range s.Former {
		fmt.Fprintf(&b, "| was %s=%d@%d", f.Name, f.Env, f.Until)
	}
	return b.String()
}

func (s lifecycleState) clone() lifecycleState {
	return lifecycleState{Names: maps.Clone(s.Names), Envs: slices.Clone(s.Envs), Former: slices.Clone(s.Former)}
}

type lifecycleNode struct {
	state lifecycleState
	key   string
}

// lifecycleModel is the sequential specification of a LifecycleCase: each
// environment behaves as linearModel says, and a name finds the environment
// that carries it at the operation's linearization point.
func lifecycleModel() porcupine.Model {
	m := porcupine.NondeterministicModel{
		Init: func() []any {
			s := lifecycleState{Names: map[string]int{}}
			return []any{lifecycleNode{s, s.String()}}
		},
		Step: func(state, input, output any) []any {
			in := input.(lifecycleInput)
			var nodes []any
			seen := map[string]bool{}
			for _, s := range lifecycleStep(state.(lifecycleNode).state, in, output.(linearOutput)) {
				if in.Barrier {
					s = s.clone()
					for i, env := range s.Envs {
						s.Envs[i] = env.settle(in.Return)
					}
					s.Former = nil
				}
				n := lifecycleNode{s, s.String()}
				if !seen[n.key] {
					seen[n.key] = true
					nodes = append(nodes, n)
				}
			}
			return nodes
		},
		Equal: func(a, b any) bool { return a.(lifecycleNode).key == b.(lifecycleNode).key },
		Hash: func(state any) uint64 {
			h := fnv.New64a()
			_, _ = h.Write([]byte(state.(lifecycleNode).key))
			return h.Sum64()
		},
		DescribeOperation: func(input, output any) string {
			in, out := input.(lifecycleInput), output.(linearOutput)
			text := in.Kind + " " + in.Env
			switch in.Kind {
			case "rename":
				text += " to " + in.To
			case "set", "resolve":
				text += " " + in.Key + "=" + in.Value
			case "delete":
				text += " " + in.Key
			}
			if in.Method != "" {
				text += fmt.Sprintf(" [%s %s #%d]", in.Method, in.Fault, in.At)
			}
			switch {
			case out.Code != "":
				text += " -> " + out.Code
			case out.Values != nil:
				text += fmt.Sprintf(" -> %v", out.Values)
			case out.Conflicts != nil:
				text += fmt.Sprintf(" saw %v", out.Conflicts)
			}
			return text
		},
		DescribeState: func(state any) string { return state.(lifecycleNode).key },
	}
	return m.ToModel()
}

func lifecycleStep(s lifecycleState, in lifecycleInput, out linearOutput) []lifecycleState {
	if out.Code == "crash" {
		// Storage failed under the call: what it wrote counts or not.
		if in.Kind == "read" {
			return []lifecycleState{s}
		}
		committed := out
		committed.Code = ""
		return append([]lifecycleState{s}, lifecycleStep(s, in, committed)...)
	}
	at, named := s.Names[in.Env]
	missing := out.Code == string(apperr.CodeEnvironmentMissing)
	switch in.Kind {
	case "create":
		switch {
		case out.Code == "" && !named:
			next := s.clone()
			next.Names[in.Env] = len(next.Envs)
			next.Envs = append(next.Envs, linearState{})
			return []lifecycleState{next}
		case out.Code == string(apperr.CodeEnvironmentExists) && named:
			return []lifecycleState{s}
		}
		return nil
	case "drop", "rename", "purge":
		if missing {
			if named {
				return nil
			}
			return []lifecycleState{s}
		}
		if !named {
			return nil
		}
		return lifecycleChange(s, in, out, at)
	}
	var next []lifecycleState
	if missing && !named {
		next = append(next, s)
	}
	if named && !missing {
		next = append(next, lifecycleWrite(s, in, out, at)...)
	}
	if in.Kind == "read" || in.Kind == "resolve" {
		// A read runs on what it found; only a write gives a former
		// environment a later effect.
		return next
	}
	for _, f := range s.Former {
		if f.Name == in.Env && in.Call < f.Until && !missing {
			next = append(next, lifecycleWrite(s, in, out, f.Env)...)
		}
	}
	return next
}

// lifecycleWrite is in on the environment at.
func lifecycleWrite(s lifecycleState, in lifecycleInput, out linearOutput, at int) []lifecycleState {
	var next []lifecycleState
	for _, env := range linearStep(s.Envs[at], linearInput{Kind: in.Kind, Key: in.Key, Value: in.Value, Call: in.Call, Return: in.Return}, out) {
		n := s.clone()
		n.Envs[at] = env.(linearState)
		next = append(next, n)
	}
	return next
}

// lifecycleChange is a deletion or rename of the environment at, which
// publishes a revision of it like any write: it fails on a conflict, and
// gives up when heads keep changing.
func lifecycleChange(s lifecycleState, in lifecycleInput, out linearOutput, at int) []lifecycleState {
	switch out.Code {
	case "", string(apperr.CodePurgeIncomplete):
		// A purge that could not delete everything still published its
		// tombstone.
	case string(apperr.CodeEditConflict):
		if s.Envs[at].conflicted() {
			return []lifecycleState{s}
		}
		return nil
	case string(apperr.CodeConflict):
		return []lifecycleState{s}
	case string(apperr.CodeEnvironmentExists):
		if _, taken := s.Names[in.To]; in.Kind == "rename" && taken {
			return []lifecycleState{s}
		}
		return nil
	default:
		return nil
	}
	next := s.clone()
	delete(next.Names, in.Env)
	next.Former = append(next.Former, formerName{Name: in.Env, Env: at, Until: in.Return})
	if in.Kind == "rename" {
		if _, taken := s.Names[in.To]; taken {
			return nil
		}
		next.Names[in.To] = at
	}
	return []lifecycleState{next}
}
