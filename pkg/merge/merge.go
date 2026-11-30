// Package merge combines concurrent versions of a secret map the way Git
// combines branches: against the merge base. A key changed on one side only is
// taken; a key changed identically everywhere is taken; a key changed to
// different values is a conflict that only a person can settle. Nothing is
// ever chosen silently.
package merge

import (
	"fmt"
	"maps"
	"slices"
	"sort"
)

// Value is one side's view of a key: a value, or deleted.
type Value struct {
	Text    string
	Deleted bool
}

func (v Value) String() string {
	if v.Deleted {
		return "(deleted)"
	}
	return v.Text
}

// Conflict lists the competing outcomes for one key, without duplicates.
type Conflict struct {
	Key        string
	Candidates []Value
}

// Choice settles one conflicted key. Delete removes the key.
type Choice struct {
	Value  string
	Delete bool
}

type side struct {
	m map[string]string
}

func (s side) get(key string) Value {
	if v, ok := s.m[key]; ok {
		return Value{Text: v}
	}
	return Value{Deleted: true}
}

// Merge combines heads against bases. bases are the merge bases of the heads:
// none when they share no history (then an empty map is the base), several
// after a criss-cross merge. choices settles conflicts the caller already
// asked a person about; a choice for a key that does not conflict is ignored.
//
// With several bases a key merges automatically only if every base yields the
// same non-conflicting outcome; otherwise it is a conflict. That never loses a
// value, but counts a change only some bases hold as one the heads made, so a
// caller that can merge the bases into one first (as git's recursive strategy
// does) should pass that instead.
func Merge(bases []map[string]string, heads []map[string]string, choices map[string]Choice) (map[string]string, []Conflict) {
	return MergeWith(bases, heads, choices, nil)
}

// Contents merges two values of key that both changed base differently, as
// Text merges a text file. It reports false when it cannot, and the key is a
// conflict.
type Contents func(key, base, ours, theirs string) (string, bool)

// MergeWith is Merge that, for a key two heads changed differently against
// one base, asks contents to merge the values before calling it a conflict.
func MergeWith(bases []map[string]string, heads []map[string]string, choices map[string]Choice, contents Contents) (map[string]string, []Conflict) {
	if len(bases) == 0 {
		bases = []map[string]string{{}}
	}
	keys := map[string]bool{}
	for _, m := range bases {
		for k := range m {
			keys[k] = true
		}
	}
	for _, m := range heads {
		for k := range m {
			keys[k] = true
		}
	}
	out := map[string]string{}
	var conflicts []Conflict
	for _, k := range slices.Sorted(maps.Keys(keys)) {
		v, ok := resolveKey(k, bases, heads)
		if !ok && contents != nil && len(bases) == 1 && len(heads) == 2 {
			base, ours, theirs := side{bases[0]}.get(k), side{heads[0]}.get(k), side{heads[1]}.get(k)
			if !base.Deleted && !ours.Deleted && !theirs.Deleted {
				if text, merged := contents(k, base.Text, ours.Text, theirs.Text); merged {
					v, ok = Value{Text: text}, true
				}
			}
		}
		if !ok {
			if c, picked := choices[k]; picked {
				if !c.Delete {
					out[k] = c.Value
				}
				continue
			}
			conflicts = append(conflicts, Conflict{Key: k, Candidates: candidates(k, heads)})
			continue
		}
		if !v.Deleted {
			out[k] = v.Text
		}
	}
	return out, conflicts
}

// MaxFoldHeads bounds how many heads Fold merges: it tries every order of
// them. A caller with more heads merges them against their common bases.
const MaxFoldHeads = 5

// Fold merges heads one at a time, as git merges a branch at a time: each head
// is merged into what the heads before it merged to, against bases(merged,
// next), the bases of heads[next] against the heads in merged. Against one
// common base for every head, a head that only carried another head's change
// forward would count as changing the key itself, a conflict nobody caused.
//
// One order alone can hide a change: an earlier step can take a value that a
// later base also holds, so a head that changed the key after that base looks
// like the only change. Fold therefore merges the heads in every order, and a
// key merges automatically only if every order merges it, to the same
// outcome. Otherwise it conflicts, listing the values of every head, unless
// choices settles it.
func Fold(heads []map[string]string, bases func(merged []int, next int) ([]map[string]string, error), choices map[string]Choice) (map[string]string, []Conflict, error) {
	return FoldWith(heads, bases, choices, nil)
}

// FoldWith is Fold whose steps merge with MergeWith and contents.
func FoldWith(heads []map[string]string, bases func(merged []int, next int) ([]map[string]string, error), choices map[string]Choice, contents Contents) (map[string]string, []Conflict, error) {
	if len(heads) == 0 {
		return map[string]string{}, nil, nil
	}
	memo := map[string][]map[string]string{}
	baseOf := func(merged []int, next int) ([]map[string]string, error) {
		set := slices.Sorted(slices.Values(merged))
		key := fmt.Sprint(set, next)
		if b, ok := memo[key]; ok {
			return b, nil
		}
		b, err := bases(set, next)
		if err != nil {
			return nil, err
		}
		memo[key] = b
		return b, nil
	}
	var outcome map[string]Value
	conflicted := map[string]bool{}
	agree := func(key string, v Value) {
		if prev, ok := outcome[key]; ok && prev != v {
			conflicted[key] = true
		}
		outcome[key] = v
	}
	first := true
	var err error
	permute(len(heads), func(order []int) bool {
		acc := heads[order[0]]
		stepConflicts := map[string]bool{}
		for i := 1; i < len(order); i++ {
			var b []map[string]string
			if b, err = baseOf(order[:i], order[i]); err != nil {
				return false
			}
			merged, conflicts := MergeWith(b, []map[string]string{acc, heads[order[i]]}, nil, contents)
			for _, c := range conflicts {
				stepConflicts[c.Key] = true
			}
			acc = merged
		}
		maps.Copy(conflicted, stepConflicts)
		keys := map[string]bool{}
		for k := range acc {
			keys[k] = true
		}
		for k := range outcome {
			keys[k] = true
		}
		if first {
			outcome = map[string]Value{}
		}
		for k := range keys {
			v := side{acc}.get(k)
			if first {
				outcome[k] = v
				continue
			}
			agree(k, v)
		}
		first = false
		return true
	})
	if err != nil {
		return nil, nil, err
	}
	out := map[string]string{}
	for k, v := range outcome {
		if !conflicted[k] && !v.Deleted {
			out[k] = v.Text
		}
	}
	var conflicts []Conflict
	for _, k := range slices.Sorted(maps.Keys(conflicted)) {
		if c, picked := choices[k]; picked {
			if !c.Delete {
				out[k] = c.Value
			}
			continue
		}
		conflicts = append(conflicts, Conflict{Key: k, Candidates: candidates(k, heads)})
	}
	return out, conflicts, nil
}

// permute calls visit with every order of 0..n-1 until visit returns false.
func permute(n int, visit func([]int) bool) {
	order := make([]int, n)
	for i := range order {
		order[i] = i
	}
	var rec func(k int) bool
	rec = func(k int) bool {
		if k == n {
			return visit(order)
		}
		for i := k; i < n; i++ {
			order[k], order[i] = order[i], order[k]
			ok := rec(k + 1)
			order[k], order[i] = order[i], order[k]
			if !ok {
				return false
			}
		}
		return true
	}
	rec(0)
}

// resolveKey applies the single-base rule per base and requires agreement.
func resolveKey(key string, bases, heads []map[string]string) (Value, bool) {
	var agreed Value
	for i, b := range bases {
		v, ok := resolveAgainst(side{b}.get(key), key, heads)
		if !ok {
			return Value{}, false
		}
		if i > 0 && v != agreed {
			return Value{}, false
		}
		agreed = v
	}
	return agreed, true
}

// resolveAgainst: heads that equal the base changed nothing. If the rest all
// agree, that is the outcome; if none changed, the base stays.
func resolveAgainst(base Value, key string, heads []map[string]string) (Value, bool) {
	changed := Value{}
	have := false
	for _, h := range heads {
		v := side{h}.get(key)
		if v == base {
			continue
		}
		if have && v != changed {
			return Value{}, false
		}
		changed, have = v, true
	}
	if !have {
		return base, true
	}
	return changed, true
}

func candidates(key string, heads []map[string]string) []Value {
	var out []Value
	for _, h := range heads {
		v := side{h}.get(key)
		if !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Deleted != out[j].Deleted {
			return !out[i].Deleted
		}
		return out[i].Text < out[j].Text
	})
	return out
}
