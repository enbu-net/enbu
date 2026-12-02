package config

import "testing"

func TestEnvironmentNamesCannotAliasPortableOutputs(t *testing.T) {
	t.Parallel()
	for _, name := range []string{".", "..", "prod.", "enbu:name", "x/y", `x\y`} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			if ValidEnvironmentName(name) {
				t.Fatal("accepted a name whose output aliases another path")
			}
		})
	}
}

func TestReservedEnvironmentNameHasPrefixedOutput(t *testing.T) {
	t.Parallel()
	cfg := &ProjectConfig{Environments: map[string]EnvironmentConfig{"CON": {}, "NUL": {}}}
	for _, name := range []string{"CON", "NUL"} {
		env, err := cfg.Environment(name)
		if err != nil || env.Output != ".env."+name {
			t.Fatalf("reserved environment name lacks safe output prefix: %v", err)
		}
	}
}

func TestEnvironmentNamesFoldCase(t *testing.T) {
	t.Parallel()
	cfg := &ProjectConfig{Environments: map[string]EnvironmentConfig{"prod": {}, "staging": {}}}
	if !cfg.HasEnvironmentFold("PROD", "") || !cfg.HasEnvironmentFold("PROD", "staging") {
		t.Fatal("a case-only twin was not found")
	}
	if cfg.HasEnvironmentFold("PROD", "prod") {
		t.Fatal("renaming prod to PROD collides with itself")
	}
}
