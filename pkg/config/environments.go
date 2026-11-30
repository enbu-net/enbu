package config

import (
	"fmt"
	"sort"
	"strings"

	"github.com/enbu-net/enbu/pkg/apperr"
)

// DefaultEnvironment is the environment a workspace starts with. Until anyone
// writes to it, it has no revision in storage, and it is stored under its own
// name.
const DefaultEnvironment = "default"

// CurrentEnvironment is the environment commands use without --env: the one
// this user switched to while it still exists, else "default", else the first.
func (cfg *ProjectConfig) CurrentEnvironment() string {
	if cfg.Current != "" && cfg.HasEnvironment(cfg.Current) {
		return cfg.Current
	}
	if cfg.HasEnvironment(DefaultEnvironment) || len(cfg.Environments) == 0 {
		return DefaultEnvironment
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
		return ResourcePrefix + inc
	}
	return ResourcePrefix + env
}

// ResourcePrefix starts the storage resource of every environment.
const ResourcePrefix = "secrets/"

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
	if !ValidEnvironmentName(name) {
		return EnvironmentConfig{}, apperr.New(apperr.CodeInvalidArgument, fmt.Sprintf("invalid environment %q", name), apperr.Params{"name": name})
	}
	env, ok := cfg.Environments[name]
	if !ok {
		return EnvironmentConfig{}, apperr.New(apperr.CodeEnvironmentMissing, fmt.Sprintf("environment %q does not exist", name), apperr.Params{"name": name})
	}
	if env.Output == "" {
		env.Output = DefaultOutput(name)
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

// DefaultOutput is the file a pull of the environment writes.
func DefaultOutput(name string) string {
	if name == "" || name == DefaultEnvironment {
		return ".env"
	}
	return ".env." + name
}

func ValidEnvironmentName(name string) bool {
	if name == "" || len(name) > 100 || strings.HasSuffix(name, ".") {
		return false
	}
	for _, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' || r == '.' {
			continue
		}
		return false
	}
	return true
}
