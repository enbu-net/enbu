package config

import (
	"fmt"
	"sort"
	"strings"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/environment"
)

// CurrentEnvironment is the environment commands use without --env: the one
// this user switched to while it still exists, else "default", else the first.
func (cfg *ProjectConfig) CurrentEnvironment() string {
	if cfg.Current != "" && cfg.HasEnvironment(cfg.Current) {
		return cfg.Current
	}
	if cfg.HasEnvironment(environment.DefaultName) || len(cfg.Environments) == 0 {
		return environment.DefaultName
	}
	return cfg.EnvironmentNames()[0]
}

// Resource names the storage lineage of an environment's secrets. An
// environment storage has not named yet is stored under its own name.
func (cfg *ProjectConfig) Resource(env string) string {
	if env == "" {
		env = cfg.CurrentEnvironment()
	}
	if inc := cfg.Environments[env].Incarnation; inc != "" {
		return environment.ResourcePrefix + inc
	}
	return environment.ResourcePrefix + env
}

func (cfg *ProjectConfig) HasEnvironment(name string) bool {
	_, exists := cfg.Environments[name]
	return exists
}

// HasEnvironmentFold reports whether an environment other than except is
// called name in any letter case. macOS and Windows would write both to the
// same file.
func (cfg *ProjectConfig) HasEnvironmentFold(name, except string) bool {
	for existing := range cfg.Environments {
		if existing != except && strings.EqualFold(existing, name) {
			return true
		}
	}
	return false
}

func (cfg *ProjectConfig) Environment(name string) (EnvironmentConfig, error) {
	if name == "" {
		name = cfg.CurrentEnvironment()
	}
	if !environment.ValidName(name) {
		return EnvironmentConfig{}, apperr.New(apperr.CodeInvalidArgument, "invalid environment name", apperr.Params{"name": name})
	}
	env, ok := cfg.Environments[name]
	if !ok {
		return EnvironmentConfig{}, apperr.New(apperr.CodeEnvironmentMissing, fmt.Sprintf("environment %q does not exist", name), apperr.Params{"name": name})
	}
	if env.Output == "" {
		env.Output = environment.OutputFile(name)
	}
	return env, nil
}

func (cfg *ProjectConfig) EnvironmentNames() []string {
	names := make([]string, 0, len(cfg.Environments))
	for name := range cfg.Environments {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
