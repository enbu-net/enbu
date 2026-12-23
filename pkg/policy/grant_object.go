package policy

import "github.com/open-policy-agent/opa/v1/ast"

const (
	grantDeviceKey = "device"
	grantActionKey = "action"
	grantTargetKey = "target"
	grantEnvKey    = "env"
	grantRoleKey   = "role"
)

var (
	grantDeviceTerm = ast.InternedTerm(grantDeviceKey)
	grantActionTerm = ast.InternedTerm(grantActionKey)
	grantTargetTerm = ast.InternedTerm(grantTargetKey)
	grantEnvTerm    = ast.InternedTerm(grantEnvKey)
	grantRoleTerm   = ast.InternedTerm(grantRoleKey)
)

// readGrantObject handles the complete, strictly recognized common shape.
// Unexpected keys, missing fields or invalid values use the original decoder
// with its detailed errors. Object counts ensure no unrecognized key is skipped.
func readGrantObject(v ast.Value, ix rosterIndex) (Grant, bool) {
	obj, ok := v.(ast.Object)
	if !ok || obj.Len() != 3 {
		return Grant{}, false
	}
	device := obj.Get(grantDeviceTerm)
	action := obj.Get(grantActionTerm)
	target := obj.Get(grantTargetTerm)
	if device == nil || action == nil || target == nil {
		return Grant{}, false
	}
	d, err := readString(device.Value)
	if err != nil {
		return Grant{}, false
	}
	a, err := readString(action.Value)
	if err != nil {
		return Grant{}, false
	}
	t, ok := readTargetObject(target.Value, ix)
	if !ok {
		return Grant{}, false
	}
	return Grant{Device: ix.canonical(d), Action: canonicalAction(a), Target: t}, true
}

func readTargetObject(v ast.Value, ix rosterIndex) (Target, bool) {
	fields, ok := v.(ast.Object)
	if !ok {
		return Target{}, false
	}
	fieldsLen := fields.Len()
	if fieldsLen > 3 {
		return Target{}, false
	}
	var t Target
	count := 0
	for _, key := range []*ast.Term{grantEnvTerm, grantDeviceTerm, grantRoleTerm} {
		if count == fieldsLen {
			break
		}
		if term := fields.Get(key); term != nil {
			value, err := readString(term.Value)
			if err != nil {
				return Target{}, false
			}
			count++
			switch key {
			case grantEnvTerm:
				t.Env = ix.canonical(value)
			case grantDeviceTerm:
				t.Device = ix.canonical(value)
			case grantRoleTerm:
				t.Role = value
			}
		}
	}
	if count != fieldsLen {
		return Target{}, false
	}
	return t, true
}
