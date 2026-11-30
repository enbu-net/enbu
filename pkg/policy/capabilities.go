package policy

import (
	"slices"

	"github.com/open-policy-agent/opa/v1/ast"
)

// allowedBuiltins are the builtins a policy may call. It is a list of what
// is allowed, not of what is refused, so a builtin a newer OPA adds stays
// out until someone checks it. Every entry is a pure function of its
// arguments: no clock, network, randomness, environment or printing, so every
// device evaluates a policy the same way.
var allowedBuiltins = []string{
	// Operators and comparison.
	"assign", "eq", "equal", "neq", "gt", "gte", "lt", "lte",
	"and", "or", "internal.member_2", "internal.member_3",
	"plus", "minus", "mul", "div", "rem",
	// Numbers and aggregates.
	"abs", "ceil", "floor", "round", "to_number", "format_int",
	"count", "sum", "product", "max", "min", "sort", "numbers.range",
	// Arrays, sets and objects.
	"array.concat", "array.slice", "array.reverse", "array.flatten",
	"union", "intersection",
	"object.get", "object.keys", "object.remove", "object.union", "object.union_n",
	"object.filter", "object.subset",
	"graph.reachable", "walk",
	// Strings.
	"concat", "contains", "startswith", "endswith", "lower", "upper", "split",
	"trim", "trim_left", "trim_right", "trim_prefix", "trim_suffix", "trim_space",
	"replace", "substring", "indexof", "sprintf",
	"strings.any_prefix_match", "strings.any_suffix_match", "strings.count",
	"strings.replace_n", "strings.split_n", "strings.reverse",
	"glob.match", "glob.quote_meta", "regex.match", "regex.is_valid",
	// Types.
	"is_array", "is_boolean", "is_null", "is_number", "is_object", "is_set", "is_string",
	"type_name",
}

// capabilities returns this OPA's capabilities with only the allowed
// builtins and no network access.
func capabilities() *ast.Capabilities {
	caps := ast.CapabilitiesForThisVersion()
	caps.Builtins = slices.DeleteFunc(caps.Builtins, func(b *ast.Builtin) bool {
		return !slices.Contains(allowedBuiltins, b.Name)
	})
	caps.AllowNet = []string{}
	return caps
}
