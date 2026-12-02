package app

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/dotenv"
)

var errNoChange = errors.New("secret unchanged")

// WorkspaceSnapshot combines the current environment and its content from
// the same verified session and project configuration.
type WorkspaceSnapshot struct {
	WorkspaceID  string
	Environments []EnvInfo
	// HiddenEnvironments counts the environments this device may not read.
	HiddenEnvironments int
	Environment        string
	Secrets            map[string]string
	Conflicts          *ConflictSet
}

func (a *App) ReadWorkspace(ctx context.Context) (snapshot WorkspaceSnapshot, err error) {
	defer apperr.NormalizeInto(&err)
	s, err := a.openSession(ctx)
	if err != nil {
		return WorkspaceSnapshot{}, err
	}
	defer s.Close()
	if err := s.loadEnvironments(ctx); err != nil {
		return WorkspaceSnapshot{}, err
	}
	env := s.cfg.CurrentEnvironment()
	snapshot = WorkspaceSnapshot{
		WorkspaceID: s.workspace, Environments: environmentInfos(s.cfg, &s.head.Control, env), Environment: env,
		HiddenEnvironments: s.hiddenEnvironments,
	}
	// An invalid explicit default still needs to show available environments
	// so a person can switch to one. There is no active resource to read.
	if _, err := s.cfg.Environment(env); apperr.Is(err, apperr.CodeEnvironmentMissing) || apperr.Is(err, apperr.CodeInvalidArgument) {
		snapshot.Environment = ""
		return snapshot, nil
	} else if err != nil {
		return WorkspaceSnapshot{}, err
	}
	read, err := s.readResource(ctx, s.resource(env), true)
	if IsNotFoundError(err) {
		return snapshot, nil
	}
	if err != nil {
		return WorkspaceSnapshot{}, err
	}
	if len(read.conflicts) != 0 {
		snapshot.Conflicts = read.conflictSet(env)
	} else if snapshot.Secrets, err = read.content.variables(config.DefaultOutput(env)); err != nil {
		return WorkspaceSnapshot{}, err
	}
	return snapshot, nil
}

func (a *App) ListSecrets(ctx context.Context, env string) (result map[string]string, err error) {
	defer apperr.NormalizeInto(&err)
	s, resolved, err := a.openEnvironment(ctx, env)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	return s.listSecrets(ctx, resolved)
}

// EnvironmentSecrets is what ListSecrets answers for one environment.
type EnvironmentSecrets struct {
	Secrets map[string]string
	Err     error
}

// ListSecretsOf is ListSecrets for each of envs, in one session: storage is
// listed and the catalog read once, instead of once per environment.
func (a *App) ListSecretsOf(ctx context.Context, envs []string) (results []EnvironmentSecrets, err error) {
	defer apperr.NormalizeInto(&err)
	s, err := a.openSession(ctx)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	if err := s.loadEnvironments(ctx); err != nil {
		return nil, err
	}
	results = make([]EnvironmentSecrets, len(envs))
	for i, env := range envs {
		resolved, err := resolveEnvironment(s.cfg, env)
		if err == nil {
			results[i].Secrets, err = s.listSecrets(ctx, resolved)
		}
		if err != nil {
			results[i] = EnvironmentSecrets{Err: apperr.Normalize(err)}
		}
	}
	return results, nil
}

func (s *session) listSecrets(ctx context.Context, resolved *ResolvedEnvironment) (map[string]string, error) {
	read, err := s.readResource(ctx, s.resource(resolved.Name), true)
	if IsNotFoundError(err) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	if err := conflictError(read.conflicts); err != nil {
		return nil, err
	}
	return read.content.variables(resolved.Output)
}

// AddSecret adds the variable key to target's .env. A target a frontend
// showed fails with CodeConflict, writing nothing, when it is no longer that
// environment (see openTarget).
func (a *App) AddSecret(ctx context.Context, target EnvironmentTarget, key, value string) (err error) {
	defer apperr.NormalizeInto(&err)
	if err := validateSecretName(key); err != nil {
		return err
	}
	return a.changeVariables(ctx, target, OpAdd, func(vars map[string]string, doc *dotenv.Document) error {
		if _, ok := vars[key]; ok {
			return apperr.New(apperr.CodeSecretExists, fmt.Sprintf("secret %s already exists", key), apperr.Params{paramKey: key})
		}
		return doc.Set(key, value)
	})
}

// EditSecret changes the value of the variable key in target's .env.
func (a *App) EditSecret(ctx context.Context, target EnvironmentTarget, key, value string) (err error) {
	defer apperr.NormalizeInto(&err)
	if err := validateSecretName(key); err != nil {
		return err
	}
	return a.changeVariables(ctx, target, OpEdit, func(vars map[string]string, doc *dotenv.Document) error {
		old, ok := vars[key]
		if !ok {
			return apperr.New(apperr.CodeSecretMissing, fmt.Sprintf("secret %s does not exist", key), apperr.Params{paramKey: key})
		}
		if old == value {
			return errNoChange
		}
		return doc.Set(key, value)
	})
}

func validateSecretName(key string) error {
	if !dotenv.ValidName(key) {
		return apperr.New(apperr.CodeSecretNameInvalid, "secret name is not a dotenv variable name", apperr.Params{paramKey: strconv.QuoteToASCII(key)})
	}
	return nil
}

// DeleteSecret removes the variable key from target's .env.
func (a *App) DeleteSecret(ctx context.Context, target EnvironmentTarget, key string) (err error) {
	defer apperr.NormalizeInto(&err)
	return a.changeVariables(ctx, target, OpDelete, func(vars map[string]string, doc *dotenv.Document) error {
		if _, ok := vars[key]; !ok {
			return errNoChange
		}
		doc.Unset(key)
		return nil
	})
}
func (a *App) SyncEnvironment(ctx context.Context, env string) (err error) {
	defer apperr.NormalizeInto(&err)
	return a.changeEnvironment(ctx, Env(env), writeRequest{op: OpSync, change: func(envContent) error { return nil }})
}
