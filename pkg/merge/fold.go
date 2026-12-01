package merge

import (
	"maps"
	"slices"
)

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
	f := folding{heads: heads, bases: memoBases(bases), contents: contents, conflicted: map[string]bool{}}
	var err error
	orders(len(heads), nearer, func(order []int) bool {
		err = f.order(order)
		return err == nil
	})
	if err != nil {
		return nil, nil, err
	}
	var r result
	r.out = map[string]string{}
	for k, v := range f.outcome {
		if !f.conflicted[k] && !v.Deleted {
			r.out[k] = v.Text
		}
	}
	for _, k := range slices.Sorted(maps.Keys(f.conflicted)) {
		r.conflict(k, choices, heads)
	}
	return r.out, r.conflicts, nil
}

// folding is the state of fold across the orders it tries.
type folding struct {
	heads    []map[string]string
	bases    func(merged []int, next int) ([]map[string]string, error)
	contents Contents
	// outcome is what the first order merged every key to; nil before it.
	outcome    map[string]Value
	conflicted map[string]bool
}

// order merges the heads in one order and records each key whose step
// conflicted or whose outcome differs from an earlier order's.
func (f *folding) order(order []int) error {
	acc := f.heads[order[0]]
	for i := 1; i < len(order); i++ {
		b, err := f.bases(order[:i], order[i])
		if err != nil {
			return err
		}
		merged, conflicts := MergeWith(b, []map[string]string{acc, f.heads[order[i]]}, nil, f.contents)
		for _, c := range conflicts {
			f.conflicted[c.Key] = true
		}
		acc = merged
	}
	if f.outcome == nil {
		f.outcome = make(map[string]Value, len(acc))
		for k, v := range acc {
			f.outcome[k] = Value{Text: v}
		}
		return nil
	}
	for k := range acc {
		f.agree(k, side{acc}.get(k))
	}
	for k := range f.outcome {
		if _, ok := acc[k]; !ok {
			f.agree(k, Value{Deleted: true})
		}
	}
	return nil
}

func (f *folding) agree(key string, v Value) {
	if prev, ok := f.outcome[key]; ok && prev != v {
		f.conflicted[key] = true
	}
	f.outcome[key] = v
}

// memoBases asks bases once per set of merged heads and next head: every
// order of the heads asks for the same few again.
func memoBases(bases func(merged []int, next int) ([]map[string]string, error)) func(merged []int, next int) ([]map[string]string, error) {
	memo := map[string][]map[string]string{}
	return func(merged []int, next int) ([]map[string]string, error) {
		set := slices.Sorted(slices.Values(merged))
		// At most MaxFoldHeads heads: one byte names each.
		key := make([]byte, 0, len(set)+1)
		for _, i := range set {
			key = append(key, byte(i))
		}
		key = append(key, byte(next))
		if b, ok := memo[string(key)]; ok {
			return b, nil
		}
		b, err := bases(set, next)
		if err != nil {
			return nil, err
		}
		memo[string(key)] = b
		return b, nil
	}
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
