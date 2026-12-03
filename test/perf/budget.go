package perf

import (
	"slices"
	"time"
)

// defaultMembers and defaultEnvs are the workspace the request budgets are
// set for: ENBU_PERF_MEMBERS's and ENBU_PERF_ENVS's defaults.
const (
	defaultMembers = 6
	defaultEnvs    = 4
)

// requestBudgets bound the storage requests of the everyday operations at
// the default size, about a quarter above what they take now, so a change
// that adds round trips fails here instead of making every command slower.
// Raise one only with a reason; lower it when an operation gets cheaper.
var requestBudgets = map[string]int64{
	"read in a new process":                14,
	"read after writes":                    21,
	"write one value (up to date)":         29,
	"write one value (idle since joining)": 82,
	"first read by the newest device":      118,
	"write joining the heads":              21,
	"remove a member":                      98,
	"give an environment role":             96,
}

// requestLatency is a typical round trip to a remote registry such as GHCR,
// to show what a request count costs a person waiting.
const requestLatency = 200 * time.Millisecond

// unmeasured lists the budgets no result names, sorted, so renaming an
// operation cannot switch its budget off without a word.
func unmeasured(results []result) []string {
	seen := map[string]bool{}
	for _, r := range results {
		seen[r.Name] = true
	}
	var missing []string
	for name := range requestBudgets {
		if !seen[name] {
			missing = append(missing, name)
		}
	}
	slices.Sort(missing)
	return missing
}

// overBudget reports the budget res exceeds, if any.
func overBudget(res result) (int64, bool) {
	b, ok := requestBudgets[res.Name]
	return b, ok && res.Members <= defaultMembers && res.Usage.Requests > b
}
