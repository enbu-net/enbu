package simulation

import "testing"

func TestScenarioTableNamesAreUnique(t *testing.T) {
	seen := map[string]bool{}
	for _, name := range Scenarios {
		if seen[name] {
			t.Errorf("scenario %q is listed twice", name)
		}
		seen[name] = true
	}
}

func TestLookupScenario(t *testing.T) {
	for _, name := range []string{"history", "disaster-witness-cold", "retained-observer-delete-warm", "observer-control-cold", "observer-state-disjoint-warm", "history-snapshot-pull-rename-cold"} {
		if _, err := lookupScenario(name); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, name := range []string{"nonexistent", "first-member", "retained-observer-value", "observer-state-conflict-hot", "history-snapshot-pull-cold"} {
		if _, err := lookupScenario(name); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}
