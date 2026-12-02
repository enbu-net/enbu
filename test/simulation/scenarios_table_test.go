package simulation

import "testing"

func TestScenarioTableNamesAreUnique(t *testing.T) {
	t.Parallel()
	seen := map[string]bool{}
	for _, name := range Scenarios {
		if seen[name] {
			t.Errorf("scenario %q is listed twice", name)
		}
		seen[name] = true
	}
}

func TestLookupScenario(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"history", "disaster-witness-cold", "retained-observer-warm", "observer-control-cold", "observer-state-disjoint-warm", "history-snapshot-pull-rename-cold", "storage-move-two-admins-swapped"} {
		if _, err := lookupScenario(name); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, name := range []string{"nonexistent", "first-member", "retained-observer-delete-warm", "observer-state-conflict-hot", "history-snapshot-pull-cold", "storage-move-nowhere"} {
		if _, err := lookupScenario(name); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}
