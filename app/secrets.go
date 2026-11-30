package app

import (
	"context"
	"fmt"
	"strconv"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/dotenv"
)

var errNoChange = fmt.Errorf("secret unchanged")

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
		WorkspaceID: s.workspace, Environments: environmentInfos(s.cfg, s.head.Control, env), Environment: env,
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
	read, err := s.readResource(ctx, s.resource(env), nil, true)
	if IsNotFoundError(err) {
		return snapshot, nil
	}
	if err != nil {
		return WorkspaceSnapshot{}, err
	}
	if len(read.conflicts) != 0 {
		snapshot.Conflicts = read.conflictSet(env)
	} else if snapshot.Secrets, err = variablesOf(read.secrets, config.DefaultOutput(env)); err != nil {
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
	read, err := s.readResource(ctx, s.resource(resolved.Name), nil, true)
	if IsNotFoundError(err) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	if err := conflictError(read.conflicts); err != nil {
		return nil, err
	}
	return variablesOf(read.secrets, resolved.Output)
}

func (a *App) AddSecret(ctx context.Context, env, key, value string) (err error) {
	defer apperr.NormalizeInto(&err)
	return a.addSecret(ctx, env, nil, key, value)
}

// AddSecretAt is AddSecret for the environment a frontend showed: it fails with
// CodeConflict, writing nothing, when target is no longer that environment.
func (a *App) AddSecretAt(ctx context.Context, target EnvironmentTarget, key, value string) (err error) {
	defer apperr.NormalizeInto(&err)
	if err := checkTarget(target); err != nil {
		return err
	}
	return a.addSecret(ctx, target.Environment, &target, key, value)
}

func (a *App) addSecret(ctx context.Context, env string, expected *EnvironmentTarget, key, value string) error {
	if err := validateSecretName(key); err != nil {
		return err
	}
	return a.changeVariables(ctx, env, expected, "add", func(vars map[string]string, doc *dotenv.Document) error {
		if _, ok := vars[key]; ok {
			return apperr.New(apperr.CodeSecretExists, fmt.Sprintf("secret %s already exists", key), apperr.Params{"key": key})
		}
		return doc.Set(key, value)
	})
}
func (a *App) EditSecret(ctx context.Context, env, key, value string) (err error) {
	defer apperr.NormalizeInto(&err)
	return a.editSecret(ctx, env, nil, key, value)
}

// EditSecretAt is EditSecret for the environment a frontend showed (see AddSecretAt).
func (a *App) EditSecretAt(ctx context.Context, target EnvironmentTarget, key, value string) (err error) {
	defer apperr.NormalizeInto(&err)
	if err := checkTarget(target); err != nil {
		return err
	}
	return a.editSecret(ctx, target.Environment, &target, key, value)
}

func (a *App) editSecret(ctx context.Context, env string, expected *EnvironmentTarget, key, value string) error {
	if err := validateSecretName(key); err != nil {
		return err
	}
	return a.changeVariables(ctx, env, expected, "edit", func(vars map[string]string, doc *dotenv.Document) error {
		old, ok := vars[key]
		if !ok {
			return apperr.New(apperr.CodeSecretMissing, fmt.Sprintf("secret %s does not exist", key), apperr.Params{"key": key})
		}
		if old == value {
			return errNoChange
		}
		return doc.Set(key, value)
	})
}

func validateSecretName(key string) error {
	if !dotenv.ValidName(key) {
		return apperr.New(apperr.CodeSecretNameInvalid, "secret name is not a dotenv variable name", apperr.Params{"key": strconv.QuoteToASCII(key)})
	}
	return nil
}
func (a *App) DeleteSecret(ctx context.Context, env, key string) (err error) {
	defer apperr.NormalizeInto(&err)
	return a.deleteSecret(ctx, env, nil, key)
}

// DeleteSecretAt is DeleteSecret for the environment a frontend showed (see AddSecretAt).
func (a *App) DeleteSecretAt(ctx context.Context, target EnvironmentTarget, key string) (err error) {
	defer apperr.NormalizeInto(&err)
	if err := checkTarget(target); err != nil {
		return err
	}
	return a.deleteSecret(ctx, target.Environment, &target, key)
}

func (a *App) deleteSecret(ctx context.Context, env string, expected *EnvironmentTarget, key string) error {
	return a.changeVariables(ctx, env, expected, "delete", func(vars map[string]string, doc *dotenv.Document) error {
		if _, ok := vars[key]; !ok {
			return errNoChange
		}
		doc.Unset(key)
		return nil
	})
}
func (a *App) SyncSecrets(ctx context.Context, env string) (err error) {
	defer apperr.NormalizeInto(&err)
	return a.changeSecret(ctx, env, "sync", func(map[string]string) error { return nil })
}
