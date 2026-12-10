package config

import (
	"testing"
)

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
