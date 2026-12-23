package policy

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/open-policy-agent/opa/v1/ast"
	"github.com/open-policy-agent/opa/v1/rego"
)

// A decision of a thousand devices holds tens of thousands of grants, so the
// policy's document is read from OPA's own values instead of going through
// JSON, which took most of an evaluation.

// output is the document a policy produced: its grants, read as OPA left
// them, and its roles as JSON.
type output struct {
	grants ast.Value // nil when the policy has no grants
	roles  json.RawMessage
}

// keepTerm hands an evaluation's result over as OPA's own term.
func keepTerm(t *ast.Term, _ *rego.EvalContext) (any, error) { return t, nil }

func readOutput(v any) (*output, error) {
	t, ok := v.(*ast.Term)
	if !ok {
		return nil, fmt.Errorf("%w: the policy produced no document", ErrInvalidDecision)
	}
	doc, ok := t.Value.(ast.Object)
	if !ok {
		return nil, fmt.Errorf("%w: the policy document is not an object", ErrInvalidDecision)
	}
	out := &output{}
	if g := doc.Get(ast.InternedTerm("grants")); g != nil {
		out.grants = g.Value
	}
	if r := doc.Get(ast.InternedTerm("roles")); r != nil {
		j, err := ast.JSON(r.Value)
		if err == nil {
			out.roles, err = json.Marshal(j)
		}
		if err != nil {
			return nil, rolesError(err)
		}
	}
	return out, nil
}

func rolesError(err error) error { return fmt.Errorf("%w: roles: %w", ErrInvalidDecision, err) }

// withUnlisted is roster as a policy sees it: with UnlistedEnv.
func withUnlisted(roster Roster) Roster {
	envs := make([]Env, len(roster.Envs), len(roster.Envs)+1)
	copy(envs, roster.Envs)
	envs = append(envs, Env{ID: UnlistedEnv, Labels: []string{}})
	roster.Envs = envs
	return roster
}

func decide(roster Roster, out *output) (*Decision, error) {
	d := &Decision{listed: make(map[string]bool, len(roster.Envs))}
	for _, e := range roster.Envs {
		if e.ID != UnlistedEnv {
			d.listed[e.ID] = true
		}
	}
	if out.roles == nil || bytes.Equal(out.roles, []byte("null")) {
		return nil, fmt.Errorf("%w: the policy declares no roles", ErrInvalidDecision)
	}
	var roles map[string]Role
	if err := strictUnmarshal(out.roles, &roles); err != nil {
		return nil, rolesError(err)
	}
	if len(roles) > maxRoles {
		return nil, fmt.Errorf("%w: the policy declares %d roles, more than %d", ErrInvalidDecision, len(roles), maxRoles)
	}
	for name, r := range roles {
		r.Name = name
		if err := r.validate(); err != nil {
			return nil, err
		}
		d.Roles = append(d.Roles, r)
	}
	slices.SortFunc(d.Roles, func(a, b Role) int { return strings.Compare(a.Name, b.Name) })

	if out.grants == nil {
		return d, nil
	}
	ix := roster.index()
	grants, err := readGrants(out.grants, ix)
	if err != nil {
		return nil, err
	}
	for _, g := range grants {
		if err := g.validate(ix, d); err != nil {
			return nil, err
		}
	}
	slices.SortFunc(grants, compareGrants)
	grants = slices.CompactFunc(grants, func(a, b Grant) bool { return compareGrants(a, b) == 0 })
	d.splitGrants(grants)
	// Validate after indexing both lists: a grant's position in the policy
	// must not matter, including grants for the unlisted environment.
	for _, list := range [][]Grant{d.Grants, d.unlisted} {
		for _, g := range list {
			if g.Action == EnvWrite && !d.Allowed(g.Device, EnvRead, g.Target) {
				return nil, fmt.Errorf("%w: env.write requires env.read on the same environment", ErrInvalidDecision)
			}
		}
	}
	return d, nil
}

// splitGrants reuses the already sorted, compacted grant storage. The
// listed and unlisted subsequences retain their original canonical order.
func (d *Decision) splitGrants(grants []Grant) {
	count := 0
	for _, g := range grants {
		if g.Target.Env == UnlistedEnv {
			count++
		}
	}
	if count > 0 {
		d.unlisted = make([]Grant, 0, count)
	}
	listed := grants[:0]
	for _, g := range grants {
		if g.Target.Env == UnlistedEnv {
			d.unlisted = append(d.unlisted, g)
		} else {
			listed = append(listed, g)
		}
	}
	clear(grants[len(listed):])
	if len(listed) > 0 {
		d.Grants = slices.Clip(listed)
	}
}

// readGrants reads a set or array of grants, each an object of exactly the
// documented fields, taking every id from the roster so a decision kept in
// memory holds no copy of them.
func readGrants(v ast.Value, ix rosterIndex) ([]Grant, error) {
	var items []*ast.Term
	switch v := v.(type) {
	case ast.Set:
		if v.Len() > maxGrants {
			return nil, grantLimitError(v.Len())
		}
		items = v.Slice()
	case *ast.Array:
		if v.Len() > maxGrants {
			return nil, grantLimitError(v.Len())
		}
		items = make([]*ast.Term, v.Len())
		for i := range items {
			items[i] = v.Elem(i)
		}
	case ast.Null:
		return nil, nil
	default:
		return nil, fmt.Errorf("%w: grants are not a set", ErrInvalidDecision)
	}
	// Decode into the final allocation. Passing the callback through
	// Object.Iter makes a temporary Grant escape once per item.
	grants := make([]Grant, len(items))
	for i, item := range items {
		if err := readGrant(item.Value, ix, &grants[i]); err != nil {
			return nil, err
		}
	}
	return grants, nil
}

func grantLimitError(count int) error {
	return fmt.Errorf("%w: the policy returned %d grants, more than %d", ErrInvalidDecision, count, maxGrants)
}

func readGrant(v ast.Value, ix rosterIndex, g *Grant) error {
	if parsed, ok := readGrantObject(v, ix); ok {
		*g = parsed
		return nil
	}
	return readGrantFields(v, ix, g)
}

var (
	grantDeviceTerm = ast.InternedTerm("device")
	grantActionTerm = ast.InternedTerm("action")
	grantTargetTerm = ast.InternedTerm("target")
	grantEnvTerm    = ast.InternedTerm("env")
	grantRoleTerm   = ast.InternedTerm("role")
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

func readGrantFields(v ast.Value, ix rosterIndex, g *Grant) error {
	err := readFields(v, func(key string, value ast.Value) error {
		switch key {
		case "device":
			s, err := readString(value)
			g.Device = ix.canonical(s)
			return err
		case "action":
			s, err := readString(value)
			g.Action = canonicalAction(s)
			return err
		case "target":
			return readFields(value, func(key string, value ast.Value) error {
				s, err := readString(value)
				switch key {
				case "env":
					g.Target.Env = ix.canonical(s)
				case "device":
					g.Target.Device = ix.canonical(s)
				case "role":
					g.Target.Role = s
				default:
					return fmt.Errorf("unknown target field %q", key)
				}
				return err
			})
		}
		return fmt.Errorf("unknown grant field %q", key)
	})
	if err != nil {
		return fmt.Errorf("%w: grants: %w", ErrInvalidDecision, err)
	}
	return nil
}

// readFields calls f for each field of an object whose keys are strings.
func readFields(v ast.Value, f func(key string, value ast.Value) error) error {
	obj, ok := v.(ast.Object)
	if !ok {
		return fmt.Errorf("%v is not an object", v)
	}
	return obj.Iter(func(k, value *ast.Term) error {
		key, ok := k.Value.(ast.String)
		if !ok {
			return fmt.Errorf("field %v is not a string", k)
		}
		return f(string(key), value.Value)
	})
}

// readString reads a string; null reads as empty, as JSON would have.
func readString(v ast.Value) (string, error) {
	switch v := v.(type) {
	case ast.String:
		return string(v), nil
	case ast.Null:
		return "", nil
	}
	return "", fmt.Errorf("%v is not a string", v)
}

func strictUnmarshal(raw []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

// rosterIndex answers whether a roster lists a device or an environment in
// constant time, for checks that run once per grant.
type rosterIndex struct {
	devices, envs map[string]bool
	ids           map[string]string // every device and environment id, by itself
}

func (r Roster) index() rosterIndex {
	ix := rosterIndex{
		devices: make(map[string]bool, len(r.Devices)),
		envs:    make(map[string]bool, len(r.Envs)),
		ids:     make(map[string]string, len(r.Devices)+len(r.Envs)),
	}
	for _, d := range r.Devices {
		ix.devices[d.ID] = true
		ix.ids[d.ID] = d.ID
	}
	for _, e := range r.Envs {
		ix.envs[e.ID] = true
		ix.ids[e.ID] = e.ID
	}
	return ix
}

// canonical returns the roster's own copy of id, or id when it lists none.
func (ix rosterIndex) canonical(id string) string {
	if c, ok := ix.ids[id]; ok {
		return c
	}
	return id
}
