package perf

import "time"

// defaultMembers is the workspace size the request budgets are set for:
// ENBU_PERF_MEMBERS's default.
const defaultMembers = 6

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

// overBudget reports the budget res exceeds, if any.
func overBudget(res result) (int64, bool) {
	b, ok := requestBudgets[res.Name]
	return b, ok && res.Members <= defaultMembers && res.Usage.Requests > b
}
