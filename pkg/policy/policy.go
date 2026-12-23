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
	"io"
	"regexp"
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
	source []byte
	query  rego.PreparedEvalQuery // the whole document: grants and roles
	change rego.PreparedEvalQuery // allow_change alone
	// changeable is whether the module defines allow_change at all.
	changeable bool
	clock      clock.Clock
	timeout    time.Duration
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
		return nil, fmt.Errorf("%w: %w", ErrInvalidPolicy, err)
	}
	if got := module.Package.Path.String(); got != "data."+Package {
		return nil, fmt.Errorf("%w: the policy declares %s, not package %s", ErrInvalidPolicy, strings.TrimPrefix(got, "data."), Package)
	}
	for _, imp := range module.Imports {
		if imp.Path.String() != "rego.v1" {
			return nil, fmt.Errorf("%w: the policy imports %s; only rego.v1 is allowed", ErrInvalidPolicy, imp.Path)
		}
	}
	prepare := func(query string) (rego.PreparedEvalQuery, error) {
		return rego.New(
			rego.Query(query),
			rego.ParsedModule(module),
			rego.Capabilities(capabilities()),
			rego.SetRegoVersion(ast.RegoV1),
			rego.StrictBuiltinErrors(true),
			rego.EnablePrintStatements(false),
		).PrepareForEval(ctx)
	}
	whole, err := prepare("data." + Package)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidPolicy, err)
	}
	change, err := prepare("data." + Package + "." + changeRule)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidPolicy, err)
	}
	return &Policy{
		source: bytes.Clone(source), query: whole, change: change, changeable: definesRule(module, changeRule),
		clock: clock.New(), timeout: Timeout,
	}, nil
}

// CompileProposed compiles a policy someone proposes to put in force, which
// must also define allow_change: without it no change could ever be made
// again. Policies already in a Control go through Compile, so a workspace
// that holds one stays readable.
func CompileProposed(ctx context.Context, source []byte) (*Policy, error) {
	p, err := Compile(ctx, source)
	if err != nil {
		return nil, err
	}
	if !p.changeable {
		return nil, fmt.Errorf("%w: the policy defines no %s rule, so no change could ever be made", ErrInvalidPolicy, changeRule)
	}
	return p, nil
}

// changeRule is the rule AllowChange evaluates.
const changeRule = "allow_change"

// definesRule reports whether module has a rule named name.
func definesRule(module *ast.Module, name string) bool {
	for _, r := range module.Rules {
		if r.Head.Name.String() == name || r.Head.Ref().String() == name {
			return true
		}
	}
	return false
}

// Source returns the module p was compiled from.
func (p *Policy) Source() []byte { return bytes.Clone(p.source) }

// WriteSource writes the source to w without copying it, for hashing.
func (p *Policy) WriteSource(w io.Writer) (int, error) { return w.Write(p.source) }

// Evaluate decides what each device of roster may do.
func (p *Policy) Evaluate(ctx context.Context, roster Roster) (*Decision, error) {
	out, err := p.eval(ctx, input{Roster: roster})
	if err != nil {
		return nil, err
	}
	return decide(withUnlisted(roster), out)
}

// AllowChange reports whether the policy accepts change to roster: a change
// that needs change.Required, signed by change.Signers. The caller derives
// Required from what the change does, and judges it by the roster and policy
// in force before it.
//
// It evaluates allow_change alone, which the default policy answers by
// looking up the grants it needs instead of listing them all. A policy whose
// grants or roles are malformed decides nothing, a change included: the
// caller judges a change only by a roster that Evaluate decides.
func (p *Policy) AllowChange(ctx context.Context, roster Roster, change Change) (bool, error) {
	if err := change.validate(); err != nil {
		return false, err
	}
	rs, err := p.run(ctx, p.change, input{Roster: roster, Change: &change})
	if err != nil {
		return false, err
	}
	if len(rs) == 0 {
		return false, nil // undefined for this change: the policy refuses it
	}
	if len(rs) != 1 || len(rs[0].Expressions) != 1 {
		return false, fmt.Errorf("%w: allow_change is not a boolean", ErrInvalidDecision)
	}
	allowed, ok := rs[0].Expressions[0].Value.(bool)
	if !ok {
		return false, fmt.Errorf("%w: allow_change is not a boolean", ErrInvalidDecision)
	}
	return allowed, nil
}

type input struct {
	Roster Roster  `json:"roster"`
	Change *Change `json:"change,omitempty"`
}

func (p *Policy) eval(ctx context.Context, in input) (*output, error) {
	rs, err := p.run(ctx, p.query, in, rego.EvalGenerateJSON(keepTerm))
	if err != nil {
		return nil, err
	}
	if len(rs) != 1 || len(rs[0].Expressions) != 1 {
		return nil, fmt.Errorf("%w: the policy produced no document", ErrInvalidDecision)
	}
	return readOutput(rs[0].Expressions[0].Value)
}

// run evaluates query with in, the roster as a policy sees it.
func (p *Policy) run(ctx context.Context, query rego.PreparedEvalQuery, in input, opts ...rego.EvalOption) (rego.ResultSet, error) {
	if err := in.Roster.validate(); err != nil {
		return nil, err
	}
	in.Roster = withUnlisted(in.Roster)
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
	// doc is the fresh, private JSON-decoded input. EvalInput would
	// round-trip it again before building the same AST; build it directly.
	parsed, err := ast.InterfaceToValue(doc)
	var rs rego.ResultSet
	if err == nil {
		rs, err = query.Eval(ctx, append(opts, rego.EvalParsedInput(parsed))...)
	}
	// OPA reports a cancellation as its own error, and checks for one only now
	// and then, so a quick evaluation can finish after its context ended.
	// Either way the cause is the context, never the policy.
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, fmt.Errorf("evaluate policy: %w", ctxErr)
	}
	if err != nil {
		return nil, fmt.Errorf("evaluate policy: %w", err)
	}
	return rs, nil
}

var roleName = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)

// ValidRoleName reports whether name may name a role.
func ValidRoleName(name string) bool { return roleName.MatchString(name) }

// ValidLabel reports whether label may label an environment. Labels follow
// the rule of role names.
func ValidLabel(label string) bool { return roleName.MatchString(label) }
