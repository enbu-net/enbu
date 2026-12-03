package cli

import (
	"testing"

	"github.com/enbu-net/enbu/app"
)

func TestVariableChangeText(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		change app.VariableChange
		want   string
	}{
		{app.VariableChange{Name: "A", Here: app.ChangeRemoved}, "removed here"},
		{app.VariableChange{Name: "B", There: app.ChangeAdded}, "added in the environment"},
		{app.VariableChange{Name: "C", Here: app.ChangeChanged, There: app.ChangeChanged, Conflict: true},
			"changed here, changed in the environment (both: push --force keeps yours)"},
		{app.VariableChange{Name: "D", Here: app.ChangeDiffers}, "differs (no earlier version to compare with)"},
	} {
		if got := variableChangeText(tc.change); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.change.Name, got, tc.want)
		}
	}
}
