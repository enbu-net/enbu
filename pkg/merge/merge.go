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
	return FoldWith(heads, bases, nil, choices, nil)
}

// Nearer reports whether head x shares strictly more history with the heads
// merged than head y shares with the heads in other: every common ancestor
// of other and y is one of merged and x, and they have more.
type Nearer func(merged []int, x int, other []int, y int) bool

// FoldWith is Fold whose steps merge with MergeWith and contents. With nearer,
// only the orders that merge nearer heads first count: git merges the heads
// that forked last first, against the bases they share. Merging two heads
// against an older base first would read a value one of them only carried
// forward, which a nearer head has since replaced, as a change of its own: a
// conflict nobody caused. Heads no closer than each other still count in
// every order.
func FoldWith(heads []map[string]string, bases func(merged []int, next int) ([]map[string]string, error), nearer Nearer, choices map[string]Choice, contents Contents) (map[string]string, []Conflict, error) {
	if len(heads) == 0 {
		return map[string]string{}, nil, nil
	}
	// A key every head holds alike merges to that value in every order,
	// whatever the bases hold, so only the keys the heads differ on are
	// folded. Concurrent heads usually differ on a few keys of many, and
	// the orders grow as n!.
	common, differ := splitKeys(heads)
	picked := make([]map[string]string, len(heads))
	for i, h := range heads {
		picked[i] = pickKeys(h, differ)
	}
	pickedBases := func(merged []int, next int) ([]map[string]string, error) {
		b, err := bases(merged, next)
		if err != nil {
			return nil, err
		}
		out := make([]map[string]string, len(b))
		for i, m := range b {
			out[i] = pickKeys(m, differ)
		}
		return out, nil
	}
	if contents != nil {
		// Every order merges the same values of a file again; merging text
		// is the costly part of a step.
		type result struct {
			text string
			ok   bool
		}
		merged := map[[4]string]result{}
		inner := contents
		contents = func(key, base, ours, theirs string) (string, bool) {
			k := [4]string{key, base, ours, theirs}
			if r, ok := merged[k]; ok {
				return r.text, r.ok
			}
			text, ok := inner(key, base, ours, theirs)
			merged[k] = result{text, ok}
			return text, ok
		}
	}
	out, conflicts, err := fold(picked, pickedBases, nearer, choices, contents)
	if err != nil {
		return nil, nil, err
	}
	maps.Copy(common, out)
	return common, conflicts, nil
}

// fold is FoldWith over every key of heads.
func fold(heads []map[string]string, bases func(merged []int, next int) ([]map[string]string, error), nearer Nearer, choices map[string]Choice, contents Contents) (map[string]string, []Conflict, error) {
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
	orders(len(heads), nearer, func(order []int) bool {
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

// splitKeys returns the keys every head holds with one value, with that value,
// and the keys the heads differ on, held by some heads only or with several
// values.
func splitKeys(heads []map[string]string) (common map[string]string, differ map[string]bool) {
	common, differ = map[string]string{}, map[string]bool{}
	for _, h := range heads {
		for k := range h {
			if _, done := common[k]; done || differ[k] {
				continue
			}
			v := h[k]
			alike := true
			for _, other := range heads {
				if w, ok := other[k]; !ok || w != v {
					alike = false
					break
				}
			}
			if alike {
				common[k] = v
			} else {
				differ[k] = true
			}
		}
	}
	return common, differ
}

// pickKeys is m restricted to keys.
func pickKeys(m map[string]string, keys map[string]bool) map[string]string {
	out := make(map[string]string, len(keys))
	for k := range keys {
		if v, ok := m[k]; ok {
			out[k] = v
		}
	}
	return out
}

// permute calls visit with every order of 0..n-1 until visit returns false.
// orders visits the orders of n heads that merge nearer heads first: the
// first pair shares no less history than any other pair, and each next head
// no less with those merged than another remaining head. Without nearer it
// visits every order.
func orders(n int, nearer Nearer, visit func([]int) bool) {
	if nearer == nil || n < 3 {
		permute(n, visit)
		return
	}
	order := make([]int, 0, n)
	used := make([]bool, n)
	var rec func() bool
	rec = func() bool {
		if len(order) == n {
			return visit(order)
		}
		for x := range n {
			if used[x] || !nearest(n, nearer, order, x, used) {
				continue
			}
			used[x] = true
			order = append(order, x)
			ok := rec()
			order = order[:len(order)-1]
			used[x] = false
			if !ok {
				return false
			}
		}
		return true
	}
	rec()
}

// nearest reports whether x may come next after order: no other choice
// shares strictly more history. The first head is any head that starts a
// nearest pair.
func nearest(n int, nearer Nearer, order []int, x int, used []bool) bool {
	switch len(order) {
	case 0:
		for y := range n {
			if y != x && nearest(n, nearer, []int{x}, y, nil) {
				return true
			}
		}
		return false
	case 1:
		for a := range n {
			for b := range n {
				if a != b && nearer([]int{a}, b, order, x) {
					return false
				}
			}
		}
		return true
	}
	for y := range n {
		if y != x && !used[y] && nearer(order, y, order, x) {
			return false
		}
	}
	return true
}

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
