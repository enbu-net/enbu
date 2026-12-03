package policy

import (
	"errors"
	"fmt"
	"strings"

	"github.com/open-policy-agent/opa/v1/ast"
	"github.com/open-policy-agent/opa/v1/topdown"
)

// Diagnostics says where err found a policy at fault, as lines and Rego
// error codes such as "line 3: rego_parse_error", and never quotes the
// source: a file passed by mistake can hold secrets, and the answer reaches
// terminals and logs. It is empty when err names no place in the policy.
func Diagnostics(err error) string {
	if parsed, ok := errors.AsType[ast.Errors](err); ok {
		parts := make([]string, 0, len(parsed))
		for _, e := range parsed {
			parts = append(parts, at(e.Location, e.Code))
		}
		return strings.Join(parts, "; ")
	}
	if evaluated, ok := errors.AsType[*topdown.Error](err); ok {
		return at(evaluated.Location, evaluated.Code)
	}
	return ""
}

func at(loc *ast.Location, code string) string {
	if loc == nil {
		return code
	}
	return fmt.Sprintf("line %d: %s", loc.Row, code)
}
