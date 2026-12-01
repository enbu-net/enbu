// Package policy evaluates a workspace's access policy: a Rego module that
// decides which device may take which action on which target.
//
// enbu has no server, so a decision protects nothing by itself. Callers turn
// it into who receives an environment's key and whose signatures they accept.
// Every device must therefore reach the same decision from the same input:
// the module may use only deterministic builtins (see allowedBuiltins), reads
// nothing but its input, and an evaluation that fails returns an error rather
// than a decision.
package policy

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/enbu-net/enbu/pkg/clock"
	"github.com/open-policy-agent/opa/v1/ast"
	"github.com/open-policy-agent/opa/v1/rego"
)

// Package is the Rego package every policy module declares.
const Package = "enbu"

const (
	// MaxSourceBytes bounds a policy module.
	MaxSourceBytes = 64 << 10
	// Timeout bounds one evaluation. Running out of time is an error, never
	// a decision, so a slow device does not decide differently from a fast
	// one: it fails the operation instead.
	Timeout = 10 * time.Second
	// maxRoles bounds the roles a policy declares.
	maxRoles = 64
	// maxGrants bounds the grants one evaluation returns.
	maxGrants = 1 << 16
)

var (
	// ErrInvalidPolicy marks a module that does not compile or breaks the
	// rules of this package.
	ErrInvalidPolicy = errors.New("invalid policy")
	// ErrInvalidDecision marks an evaluation result that is not a decision.
	ErrInvalidDecision = errors.New("invalid policy decision")
)

//go:embed default.rego
var defaultSource []byte

// DefaultSource returns the policy a workspace starts with.
func DefaultSource() []byte { return bytes.Clone(defaultSource) }

// Policy is a compiled policy module.
type Policy struct {
	source  []byte
	query   rego.PreparedEvalQuery
	clock   clock.Clock
	timeout time.Duration
}

// Compile parses and prepares a policy module. The module must declare
// package enbu, import nothing but rego.v1, and call only allowed builtins.
func Compile(ctx context.Context, source []byte) (*Policy, error) {
	if len(source) == 0 {
		return nil, fmt.Errorf("%w: the policy is empty", ErrInvalidPolicy)
	}
	if len(source) > MaxSourceBytes {
		return nil, fmt.Errorf("%w: the policy is %d bytes, more than %d", ErrInvalidPolicy, len(source), MaxSourceBytes)
	}
	module, err := ast.ParseModuleWithOpts("policy.rego", string(source), ast.ParserOptions{RegoVersion: ast.RegoV1})
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidPolicy, err)
	}
	if got := module.Package.Path.String(); got != "data."+Package {
		return nil, fmt.Errorf("%w: the policy declares %s, not package %s", ErrInvalidPolicy, strings.TrimPrefix(got, "data."), Package)
	}
	for _, imp := range module.Imports {
		if imp.Path.String() != "rego.v1" {
			return nil, fmt.Errorf("%w: the policy imports %s; only rego.v1 is allowed", ErrInvalidPolicy, imp.Path)
		}
	}
	prepared, err := rego.New(
		rego.Query("data."+Package),
		rego.ParsedModule(module),
		rego.Capabilities(capabilities()),
		rego.SetRegoVersion(ast.RegoV1),
		rego.StrictBuiltinErrors(true),
		rego.EnablePrintStatements(false),
	).PrepareForEval(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidPolicy, err)
	}
	return &Policy{source: bytes.Clone(source), query: prepared, clock: clock.New(), timeout: Timeout}, nil
}

// Source returns the module p was compiled from.
func (p *Policy) Source() []byte { return bytes.Clone(p.source) }

// Evaluate decides what each device of roster may do.
func (p *Policy) Evaluate(ctx context.Context, roster Roster) (*Decision, error) {
	out, err := p.eval(ctx, input{Roster: roster})
	if err != nil {
		return nil, err
	}
	return decide(roster, out)
}

// AllowChange reports whether the policy accepts change to roster: a change
// that needs change.Required, signed by change.Signers. The caller derives
// Required from what the change does, and judges it by the roster and policy
// in force before it.
func (p *Policy) AllowChange(ctx context.Context, roster Roster, change Change) (bool, error) {
	if err := change.validate(); err != nil {
		return false, err
	}
	out, err := p.eval(ctx, input{Roster: roster, Change: &change})
	if err != nil {
		return false, err
	}
	// A policy whose grants or roles are malformed decides nothing, a change
	// included.
	if _, err := decide(roster, out); err != nil {
		return false, err
	}
	if out.AllowChange == nil {
		return false, nil
	}
	var allowed *bool
	if err := json.Unmarshal(out.AllowChange, &allowed); err != nil || allowed == nil {
		return false, fmt.Errorf("%w: allow_change is not a boolean", ErrInvalidDecision)
	}
	return *allowed, nil
}

type input struct {
	Roster Roster  `json:"roster"`
	Change *Change `json:"change,omitempty"`
}

type output struct {
	Grants      json.RawMessage `json:"grants"`
	Roles       json.RawMessage `json:"roles"`
	AllowChange json.RawMessage `json:"allow_change"`
}

func (p *Policy) eval(ctx context.Context, in input) (*output, error) {
	if err := in.Roster.validate(); err != nil {
		return nil, err
	}
	// The input goes through JSON so the module sees exactly the documented
	// field names, whatever the Go types look like.
	raw, err := json.Marshal(in)
	if err != nil {
		return nil, fmt.Errorf("encode policy input: %w", err)
	}
	var doc any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("decode policy input: %w", err)
	}
	ctx, cancel := clock.WithTimeout(ctx, p.clock, p.timeout)
	defer cancel()
	rs, err := p.query.Eval(ctx, rego.EvalInput(doc))
	if err != nil {
		return nil, fmt.Errorf("evaluate policy: %w", err)
	}
	// OPA checks for cancellation only now and then, so a quick evaluation
	// can finish after its context ended. Such a result is never a decision.
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("evaluate policy: %w", err)
	}
	if len(rs) != 1 || len(rs[0].Expressions) != 1 {
		return nil, fmt.Errorf("%w: the policy produced no document", ErrInvalidDecision)
	}
	raw, err = json.Marshal(rs[0].Expressions[0].Value)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidDecision, err)
	}
	var out output
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidDecision, err)
	}
	return &out, nil
}

func decide(roster Roster, out *output) (*Decision, error) {
	d := &Decision{}
	if out.Roles == nil {
		return nil, fmt.Errorf("%w: the policy declares no roles", ErrInvalidDecision)
	}
	var roles map[string]Role
	if err := strictUnmarshal(out.Roles, &roles); err != nil {
		return nil, fmt.Errorf("%w: roles: %v", ErrInvalidDecision, err)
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

	if out.Grants != nil {
		var grants []Grant
		if err := strictUnmarshal(out.Grants, &grants); err != nil {
			return nil, fmt.Errorf("%w: grants: %v", ErrInvalidDecision, err)
		}
		if len(grants) > maxGrants {
			return nil, fmt.Errorf("%w: the policy returned %d grants, more than %d", ErrInvalidDecision, len(grants), maxGrants)
		}
		ix := roster.index()
		for _, g := range grants {
			if err := g.validate(ix, d); err != nil {
				return nil, err
			}
		}
		slices.SortFunc(grants, compareGrants)
		d.Grants = slices.CompactFunc(grants, func(a, b Grant) bool { return compareGrants(a, b) == 0 })
	}
	return d, nil
}

func strictUnmarshal(raw []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

var roleName = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)

// ValidRoleName reports whether name may name a role.
func ValidRoleName(name string) bool { return roleName.MatchString(name) }

// ValidLabel reports whether label may label an environment. Labels follow
// the rule of role names.
func ValidLabel(label string) bool { return roleName.MatchString(label) }
