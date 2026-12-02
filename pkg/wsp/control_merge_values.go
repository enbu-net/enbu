package wsp

import "slices"

func policyOf(c *Control) []byte  { return c.Policy }
func storageOf(c *Control) string { return c.Storage }
func sameString(a, b string) bool { return a == b }

// agreedChange is base's value of get unless the heads that changed it agree
// on one new value.
func agreedChange[T any](base *Control, heads []Control, get func(*Control) T, equal func(a, b T) bool) T {
	was := get(base)
	var changed []T
	for i := range heads {
		v := get(&heads[i])
		if !equal(v, was) && !slices.ContainsFunc(changed, func(c T) bool { return equal(c, v) }) {
			changed = append(changed, v)
		}
	}
	if len(changed) == 1 {
		return changed[0]
	}
	return was
}

// commonValue is the heads' value of get when every head has the same one,
// else base's.
func commonValue[T any](base *Control, heads []Control, get func(*Control) T, equal func(a, b T) bool) T {
	first := get(&heads[0])
	for i := range heads[1:] {
		if !equal(get(&heads[i+1]), first) {
			return get(base)
		}
	}
	return first
}

// movedStorage is the storage the heads moved to: base's when none moved, else
// the smallest URL any head moved to, so every merge of the same moves goes
// to the same place.
func movedStorage(base *Control, heads []Control) string {
	out := base.Storage
	for i := range heads {
		h := &heads[i]
		if h.Storage != base.Storage && (out == base.Storage || h.Storage < out) {
			out = h.Storage
		}
	}
	return out
}
