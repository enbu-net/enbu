package policy

import "strings"

// compareGrants orders grants by device, action, then target. It compares
// field by field, without building a key, since a decision of a thousand
// devices sorts and searches tens of thousands of grants.
func compareGrants(a, b Grant) int {
	if c := strings.Compare(a.Device, b.Device); c != 0 {
		return c
	}
	if c := strings.Compare(string(a.Action), string(b.Action)); c != 0 {
		return c
	}
	if c := strings.Compare(a.Target.Env, b.Target.Env); c != 0 {
		return c
	}
	if c := strings.Compare(a.Target.Device, b.Target.Device); c != 0 {
		return c
	}
	return strings.Compare(a.Target.Role, b.Target.Role)
}

// canonicalActions holds the policy's own action strings instead of retaining
// the copies of those strings from the evaluated AST.
var canonicalActions = func() map[string]Action {
	m := make(map[string]Action, len(actionKinds))
	for a := range actionKinds {
		m[string(a)] = a
	}
	return m
}()

// canonicalAction returns the Action constant named s, or s.
func canonicalAction(s string) Action {
	if a, ok := canonicalActions[s]; ok {
		return a
	}
	return Action(s)
}
