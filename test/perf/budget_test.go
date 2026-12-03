package perf

import "testing"

func TestOverBudgetOnlyAtTheDefaultSize(t *testing.T) {
	t.Parallel()
	name := "read in a new process"
	limit := requestBudgets[name]
	for _, tc := range []struct {
		members  int
		requests int64
		over     bool
	}{
		{defaultMembers, limit, false},
		{defaultMembers, limit + 1, true},
		{defaultMembers * 10, limit * 10, false},
	} {
		res := result{Name: name, Members: tc.members, Usage: usage{Requests: tc.requests}}
		if _, over := overBudget(res); over != tc.over {
			t.Errorf("%d members, %d requests: over = %v, want %v", tc.members, tc.requests, over, tc.over)
		}
	}
	if _, over := overBudget(result{Name: "an operation without a budget", Members: 1, Usage: usage{Requests: 1 << 20}}); over {
		t.Error("an operation without a budget is over it")
	}
}

func TestUnmeasuredNamesEveryBudgetNoOperationReported(t *testing.T) {
	t.Parallel()
	var all []result
	for name := range requestBudgets {
		all = append(all, result{Name: name})
	}
	if got := unmeasured(all); len(got) != 0 {
		t.Fatalf("every budget measured: unmeasured = %v", got)
	}
	missing := all[0].Name
	if got := unmeasured(all[1:]); len(got) != 1 || got[0] != missing {
		t.Fatalf("unmeasured = %v, want [%s]", got, missing)
	}
}
