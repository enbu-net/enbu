package simulation

import (
	"cmp"
	"fmt"
	"hash/fnv"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/anishathalye/porcupine"
	"github.com/enbu-net/enbu/pkg/apperr"
)

// linearKey is one key of the model: one candidate when it is clean (deleted
// for an absent key that was once written), several when concurrent writes
// left a conflict. Until is the latest return of a write to the key: a later
// write that started before it may have missed that write and forked.
//
// Earlier holds every value the key had before, with the return of the write
// that replaced it (deleted for a key never written). A writer that started
// before that return may still have seen the value, and a conflict also
// lists the value of a head that did not change the key.
//
// Bases are the values the branches of a conflict forked from: what a 3-way
// merge compares each branch with.
type linearKey struct {
	Candidates []string
	Earlier    []linearVersion
	// Older are values replaced before a barrier (see settle): no later
	// writer can have seen them, but a conflict may still list one.
	Older []string
	Bases []string
	Until int64
}

// fork is k after a write of value that may have missed the latest writes:
// it started at call, so it forked from a value replaced after that.
func (k linearKey) fork(value string, call, until int64) linearKey {
	n := k.next(value, true, until)
	n.Bases = slices.Clone(k.Bases)
	for _, v := range k.Earlier {
		if v.Replaced > call {
			n.Bases = append(n.Bases, v.Value)
		}
	}
	slices.Sort(n.Bases)
	n.Bases = slices.Compact(n.Bases)
	return n
}

type linearVersion struct {
	Value    string
	Replaced int64
}

// next is k after a write of value; fork keeps the current candidates too.
func (k linearKey) next(value string, fork bool, until int64) linearKey {
	n := linearKey{Candidates: []string{value}, Earlier: slices.Clone(k.Earlier), Older: k.Older, Until: max(k.Until, until)}
	if fork {
		n.Candidates = append(slices.Clone(k.Candidates), value)
	}
	replaced := k.Candidates
	if len(replaced) == 0 {
		replaced = []string{deleted}
	}
	for _, c := range replaced {
		if !slices.Contains(n.Candidates, c) {
			n.Earlier = append(n.Earlier, linearVersion{Value: c, Replaced: until})
		}
	}
	slices.Sort(n.Candidates)
	n.Candidates = slices.Compact(n.Candidates)
	slices.SortFunc(n.Earlier, func(a, b linearVersion) int {
		return cmp.Or(strings.Compare(a.Value, b.Value), cmp.Compare(a.Replaced, b.Replaced))
	})
	n.Earlier = slices.Compact(n.Earlier)
	return n
}

// sawBefore reports whether a writer that started at call may have seen the
// key in a state where want holds.
func (k linearKey) sawBefore(call int64, want func(present bool) bool) bool {
	for _, v := range k.Earlier {
		if v.Replaced > call && want(v.Value != deleted) {
			return true
		}
	}
	return false
}

type linearState map[string]linearKey

func (s linearState) conflicted() bool {
	for _, k := range s {
		if len(k.Candidates) > 1 {
			return true
		}
	}
	return false
}

// missed reports whether a write that succeeded, or failed on its own key,
// can follow s: there is no conflict, or it started before every conflicting
// key's latest write returned, so it may not have seen that write.
func (s linearState) missed(in linearInput) bool {
	for _, k := range s {
		if len(k.Candidates) > 1 && in.Call >= k.Until {
			return false
		}
	}
	return true
}

func (s linearState) present(key string) bool {
	k, ok := s[key]
	return ok && len(k.Candidates) == 1 && k.Candidates[0] != deleted
}

func (s linearState) values() map[string]string {
	out := map[string]string{}
	for key, k := range s {
		if len(k.Candidates) == 1 && k.Candidates[0] != deleted {
			out[key] = k.Candidates[0]
		}
	}
	return out
}

func (s linearState) with(key string, k linearKey) linearState {
	out := make(linearState, len(s)+1)
	maps.Copy(out, s)
	out[key] = k
	return out
}

func (s linearState) String() string {
	keys := slices.Sorted(maps.Keys(s))
	var b strings.Builder
	b.WriteByte('{')
	show := func(v string) {
		if v == deleted {
			v = "<deleted>"
		}
		b.WriteString(v)
	}
	for i, key := range keys {
		k := s[key]
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(key)
		b.WriteByte('=')
		for j, c := range k.Candidates {
			if j > 0 {
				b.WriteByte('|')
			}
			show(c)
		}
		b.WriteByte('@')
		b.WriteString(strconv.FormatInt(k.Until, 10))
		b.WriteString("(earlier [")
		for j, v := range k.Earlier {
			if j > 0 {
				b.WriteByte(' ')
			}
			b.WriteByte('{')
			show(v.Value)
			b.WriteByte(' ')
			b.WriteString(strconv.FormatInt(v.Replaced, 10))
			b.WriteByte('}')
		}
		b.WriteString("] older ")
		for j, v := range k.Older {
			if j > 0 {
				b.WriteByte('|')
			}
			show(v)
		}
		b.WriteString(" bases ")
		for j, v := range k.Bases {
			if j > 0 {
				b.WriteByte('|')
			}
			show(v)
		}
		b.WriteByte(')')
	}
	b.WriteByte('}')
	return b.String()
}

// settle drops what no later operation can use once a barrier, an operation
// that runs alone, returned at ret: every later operation starts after it, so
// it saw every value replaced before and every write that returned before.
// Their values stay in Older, which a listed conflict may still carry forward.
// Without this, the state of a long history keeps every value it ever held
// with its time, and states that differ only there multiply.
func (s linearState) settle(ret int64) linearState {
	out := make(linearState, len(s))
	for key, k := range s {
		n := linearKey{Candidates: k.Candidates, Bases: k.Bases, Until: k.Until, Older: slices.Clone(k.Older)}
		if n.Until <= ret {
			n.Until = 0
		}
		for _, v := range k.Earlier {
			if v.Replaced > ret {
				n.Earlier = append(n.Earlier, v)
			} else {
				n.Older = append(n.Older, v.Value)
			}
		}
		slices.Sort(n.Older)
		n.Older = slices.Compact(n.Older)
		out[key] = n
	}
	return out
}

// linearNode is a model state with its canonical text, which Equal and Hash
// compare instead of rendering the state every time.
type linearNode struct {
	state linearState
	key   string
}

func node(s linearState) linearNode { return linearNode{state: s, key: s.String()} }

// linearModel is the sequential specification of one environment as the
// application promises it. A write that finished before another started is
// seen by it. Writes that overlap may instead fork: the later one in the
// linearization then joins the key's candidates, and while any key has more
// than one, reads and writes fail with secret_conflict until resolved. The
// model allows a fork but never requires one, so a schedule where one writer
// saw the other is accepted as an ordinary overwrite.
func linearModel() porcupine.Model {
	m := porcupine.NondeterministicModel{
		Init: func() []any { return []any{node(linearState{})} },
		Step: func(state, input, output any) []any {
			in := input.(linearInput)
			next := linearStep(state.(linearNode).state, in, output.(linearOutput))
			nodes := make([]any, 0, len(next))
			seen := map[string]bool{}
			for _, st := range next {
				s := st.(linearState)
				if in.Barrier {
					s = s.settle(in.Return)
				}
				n := node(s)
				if !seen[n.key] {
					seen[n.key] = true
					nodes = append(nodes, n)
				}
			}
			return nodes
		},
		Equal: func(a, b any) bool { return a.(linearNode).key == b.(linearNode).key },
		Hash: func(state any) uint64 {
			h := fnv.New64a()
			_, _ = h.Write([]byte(state.(linearNode).key))
			return h.Sum64()
		},
		DescribeOperation: func(input, output any) string {
			in, out := input.(linearInput), output.(linearOutput)
			text := in.Kind
			if in.Key != "" {
				text += " " + in.Key
			}
			if in.Kind != "read" && in.Kind != "delete" && in.Kind != "sync" && in.Kind != "compact" {
				text += "=" + in.Value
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
		DescribeState: func(state any) string { return state.(linearNode).key },
	}
	return m.ToModel()
}

func linearStep(s linearState, in linearInput, out linearOutput) []any {
	unchanged := []any{s}
	conflicted := s.conflicted()
	switch out.Code {
	case string(apperr.CodeSecretConflict):
		if !conflicted || in.Kind == "resolve" {
			return nil
		}
		states := []any{s}
		// A write that raced a compaction may have published below its
		// floor, then met the conflict writing again above it. If the
		// compaction kept that history, the first revision stays, with the
		// effect it would have had as a successful write. It published
		// before seeing the conflict, so it must have missed it.
		if in.Racing && slices.Contains([]string{"set", "add", "edit", "delete"}, in.Kind) && s.missed(in) {
			states = append(states, linearStep(s, in, linearOutput{})...)
		}
		return states
	case string(apperr.CodeConflict):
		// Retries ran out or compaction met sibling heads: nothing was written.
		// A resolve runs alone between rounds, so its heads cannot move.
		if in.Kind != "read" && in.Kind != "resolve" {
			return unchanged
		}
		return nil
	case string(apperr.CodeSecretExists):
		if in.Kind == "add" && s.missed(in) && s.present(in.Key) {
			return unchanged
		}
		return nil
	case string(apperr.CodeSecretMissing):
		if in.Kind == "edit" && s.missed(in) && !s.present(in.Key) {
			return unchanged
		}
		return nil
	case "":
	default:
		return nil
	}
	switch in.Kind {
	case "read":
		if !conflicted && reflect.DeepEqual(s.values(), out.Values) {
			return unchanged
		}
		return nil
	case "sync", "compact":
		if s.missed(in) {
			return s.escaped(in)
		}
		return nil
	case "resolve":
		if len(out.Conflicts) == 0 {
			if !conflicted {
				return unchanged
			}
			return nil
		}
		next := s
		for key, k := range s {
			if len(k.Candidates) > 1 && !sawCandidates(k, out.Conflicts[key]) {
				return nil
			}
		}
		for key := range out.Conflicts {
			k := s[key]
			if len(k.Candidates) < 2 {
				return nil
			}
			next = next.with(key, k.next(in.Value, false, in.Return))
		}
		return []any{next}
	}
	if !s.missed(in) {
		return nil
	}
	value := in.Value
	if in.Kind == "delete" {
		value = deleted
	}
	k, written := s[in.Key]
	present := s.present(in.Key)
	// Overwrite: the writer saw every earlier write to the key.
	var states []any
	switch {
	case in.Kind == "delete" && !present:
		states = append(states, s) // nothing to delete, nothing published
	case in.Kind == "add" && present, in.Kind == "edit" && !present:
		// Only a writer that missed the latest write could succeed here.
	case len(k.Candidates) > 1:
		// A writer that saw every branch of a conflict fails on it; one that
		// missed a branch replaces a branch below.
	default:
		states = append(states, s.with(in.Key, k.next(value, false, in.Return)))
	}
	// Fork: the writer started before the latest write to the key returned, so
	// both may have published from the same heads. It acted on a value it may
	// have seen then, so an add needs the key absent there, an edit or delete
	// present.
	precondition := func(present bool) bool {
		switch in.Kind {
		case "add":
			return !present
		case "edit", "delete":
			return present
		}
		return true
	}
	if written && in.Call < k.Until && k.sawBefore(in.Call, precondition) {
		states = append(states, s.with(in.Key, k.fork(value, in.Call, in.Return)))
	}
	// A writer that missed a conflict wrote on one branch of it, the one
	// holding c, which its operation must accept. Its head replaces that
	// branch. When it returns the key to the value the branches forked from,
	// the merge sees that branch as unchanged, and c drops out of the
	// conflict.
	if len(k.Candidates) > 1 {
		toBase := slices.Contains(k.Bases, value)
		for _, c := range k.Candidates {
			if !precondition(c != deleted) {
				continue
			}
			rest := slices.DeleteFunc(slices.Clone(k.Candidates), func(v string) bool { return v == c })
			n := k.next(value, false, in.Return)
			n.Bases = k.Bases
			n.Candidates = append(slices.Clone(rest), value)
			slices.Sort(n.Candidates)
			n.Candidates = slices.Compact(n.Candidates)
			states = append(states, s.with(in.Key, n))
			if toBase {
				n.Candidates = rest
				states = append(states, s.with(in.Key, n))
			}
		}
	}
	var all []any
	for _, st := range states {
		all = append(all, st.(linearState).escaped(in)...)
	}
	return all
}

// escaped is s and, for a write racing a compaction, every state that write
// may have left when it escaped the compaction: its author did not see the
// record and the compaction's listing did not show the write, so the
// compaction deleted the write's merge base. Readers then merge it against
// every head as a possible base, and each key whose value at the write's base
// differs from the current one becomes a conflict between the two. The base is
// a state the writer may have read, so each key's value there is one replaced
// after the write started.
func (s linearState) escaped(in linearInput) []any {
	if !in.Escaping || in.Kind == "compact" {
		return []any{s}
	}
	keys := slices.Sorted(maps.Keys(s))
	states := []linearState{s}
	for _, key := range keys {
		k := s[key]
		var next []linearState
		for _, st := range states {
			next = append(next, st)
			for _, v := range k.Earlier {
				if v.Replaced <= in.Call || slices.Contains(k.Candidates, v.Value) {
					continue
				}
				n := k
				n.Candidates = append(slices.Clone(k.Candidates), v.Value)
				slices.Sort(n.Candidates)
				n.Until = max(k.Until, in.Return)
				next = append(next, st.with(key, n))
			}
		}
		states = next
	}
	out := make([]any, len(states))
	for i, st := range states {
		out[i] = st
	}
	return out
}

// sawCandidates reports whether a listed conflict holds every modelled
// candidate and otherwise only earlier values of the key.
func sawCandidates(k linearKey, seen []string) bool {
	for _, c := range k.Candidates {
		if !slices.Contains(seen, c) {
			return false
		}
	}
	for _, c := range seen {
		if !slices.Contains(k.Candidates, c) && !slices.Contains(k.Older, c) && !slices.ContainsFunc(k.Earlier, func(v linearVersion) bool { return v.Value == c }) {
			return false
		}
	}
	return true
}
