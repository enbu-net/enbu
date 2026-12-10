package environment

import "testing"

func TestValidName(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		want bool
	}{
		{"default", true},
		{"dev", true},
		{"stage-1", true},
		{"prod.us", true},
		{"", false},
		{"prod/us", false},
		{"prod us", false},
	}
	for _, tt := range tests {
		if got := ValidName(tt.name); got != tt.want {
			t.Errorf("ValidName(%q) = %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestEnvironmentNamesCannotAliasPortableOutputs(t *testing.T) {
	t.Parallel()
	for _, name := range []string{".", "..", "prod.", "enbu:name", "x/y", `x\y`} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			if ValidName(name) {
				t.Fatal("accepted a name whose output aliases another path")
			}
		})
	}
}
