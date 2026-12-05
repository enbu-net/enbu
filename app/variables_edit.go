package app

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/dotenv"
	"github.com/enbu-net/enbu/pkg/environment"
)

var errNoChange = errors.New("nothing changed")

// A key-value file is any file of an environment whose content reads as
// KEY=VALUE lines (dotenv), whatever its name: enbu decides by what a file
// holds, never by its path. Its variables can be read and changed one by one,
// here and in the frontends, without editing the file; comments and order
// stay as they are.

// VariableFile is one key-value file of an environment and its variables.
type VariableFile struct {
	Path      string            `json:"path"`
	Variables map[string]string `json:"variables"`
}

// WorkspaceSnapshot combines the current environment and its content from
// the same verified session and project configuration.
type WorkspaceSnapshot struct {
	WorkspaceID  string
	Environments []EnvInfo
	// HiddenEnvironments counts the environments this device may not read.
	HiddenEnvironments int
	Environment        string
	// Output is the environment's .env file, the one a frontend offers to
	// start when the environment has no key-value file yet.
	Output string
	// Variables are the environment's key-value files, by path.
	Variables []VariableFile
	Conflicts *ConflictSet
}

func (a *App) ReadWorkspace(ctx context.Context) (snapshot WorkspaceSnapshot, err error) {
	defer apperr.NormalizeInto(&err)
	// The desktop resolves conflicts from this snapshot, a conflict that
	// stops a follow included.
	s, err := a.openSession(stayToResolve(ctx))
	if err != nil {
		return WorkspaceSnapshot{}, err
	}
	defer s.Close()
	if err := s.loadEnvironments(ctx); err != nil {
		return WorkspaceSnapshot{}, err
	}
	env := s.cfg.CurrentEnvironment()
	if s.stoppedBy != "" {
		// Show the conflict that keeps this device from following first.
		env = s.stoppedBy
	}
	snapshot = WorkspaceSnapshot{
		WorkspaceID: s.workspace, Environments: environmentInfos(s.cfg, &s.head.Control, env), Environment: env,
		HiddenEnvironments: s.hiddenEnvironments, Variables: []VariableFile{},
	}
	// An invalid explicit default still needs to show available environments
	// so a person can switch to one. There is no active resource to read.
	envConfig, err := s.cfg.Environment(env)
	if apperr.Is(err, apperr.CodeEnvironmentMissing) || apperr.Is(err, apperr.CodeInvalidArgument) {
		snapshot.Environment = ""
		return snapshot, nil
	} else if err != nil {
		return WorkspaceSnapshot{}, err
	}
	snapshot.Output = envConfig.Output
	read, err := s.readResource(ctx, s.resource(env), true)
	if IsNotFoundError(err) {
		return snapshot, nil
	}
	if err != nil {
		return WorkspaceSnapshot{}, err
	}
	if len(read.conflicts) != 0 {
		snapshot.Conflicts = read.conflictSet(env)
	} else {
		snapshot.Variables = variableFiles(read.content)
	}
	return snapshot, nil
}

// variableFiles are c's key-value files, sorted by path.
func variableFiles(c environment.Content) []VariableFile {
	out := []VariableFile{}
	for _, k := range slices.Sorted(maps.Keys(c)) {
		path, ok := strings.CutPrefix(k, environment.FilePrefix)
		if !ok || path == "" {
			continue
		}
		if doc, err := c.Document(path); err == nil {
			out = append(out, VariableFile{Path: path, Variables: doc.Values()})
		}
	}
	return out
}

// ListVariables reads the variables of the key-value file at path in env:
// none when the environment has no such file. An empty path is the
// environment's .env file.
func (a *App) ListVariables(ctx context.Context, env, path string) (result map[string]string, err error) {
	defer apperr.NormalizeInto(&err)
	s, resolved, err := a.openEnvironment(ctx, env)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	return s.listVariables(ctx, resolved, path)
}

// EnvironmentVariables is what ListVariables answers for one environment.
type EnvironmentVariables struct {
	Variables map[string]string
	Err       error
}

// ListVariablesOf is ListVariables of each environment's .env file, in one
// session: storage is listed and the catalog read once, instead of once per
// environment.
func (a *App) ListVariablesOf(ctx context.Context, envs []string) (results []EnvironmentVariables, err error) {
	defer apperr.NormalizeInto(&err)
	s, err := a.openSession(ctx)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	if err := s.loadEnvironments(ctx); err != nil {
		return nil, err
	}
	results = make([]EnvironmentVariables, len(envs))
	for i, env := range envs {
		resolved, err := resolveEnvironment(s.cfg, env)
		if err == nil {
			results[i].Variables, err = s.listVariables(ctx, resolved, "")
		}
		if err != nil {
			results[i] = EnvironmentVariables{Err: apperr.Normalize(err)}
		}
	}
	return results, nil
}

func (s *session) listVariables(ctx context.Context, resolved *ResolvedEnvironment, path string) (map[string]string, error) {
	path, err := variablePath(path, resolved)
	if err != nil {
		return nil, err
	}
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
	return read.content.Variables(fileIn(read.content, path, resolved.Output))
}

// variablePath is path cleaned, or the environment's .env file when empty.
func variablePath(path string, resolved *ResolvedEnvironment) (string, error) {
	if path == "" {
		return resolved.Output, nil
	}
	return environment.CleanPath(path)
}

// AddVariable adds the variable key to the key-value file at path in target,
// creating the file if the environment has none there. A target a frontend
// showed fails with CodeConflict, writing nothing, when it is no longer that
// environment (see openTarget).
func (a *App) AddVariable(ctx context.Context, target EnvironmentTarget, path, key, value string) (err error) {
	defer apperr.NormalizeInto(&err)
	if err := validateVariableName(key); err != nil {
		return err
	}
	_, err = a.changeVariables(ctx, target, path, OpAdd, func(doc *dotenv.Document) error {
		if _, ok := doc.Values()[key]; ok {
			return apperr.New(apperr.CodeVariableExists, fmt.Sprintf("variable %s already exists", key), apperr.Params{paramKey: key})
		}
		return doc.Set(key, value) // a new variable
	})
	return err
}

// EditVariable changes the value of the variable key in the key-value file at
// path in target.
func (a *App) EditVariable(ctx context.Context, target EnvironmentTarget, path, key, value string) (err error) {
	defer apperr.NormalizeInto(&err)
	if err := validateVariableName(key); err != nil {
		return err
	}
	_, err = a.changeVariables(ctx, target, path, OpEdit, func(doc *dotenv.Document) error {
		old, ok := doc.Values()[key]
		if !ok {
			return apperr.New(apperr.CodeVariableMissing, fmt.Sprintf("variable %s does not exist", key), apperr.Params{paramKey: key})
		}
		if old == value {
			return errNoChange
		}
		return doc.Set(key, value)
	})
	return err
}

// DeleteVariable removes the variable key from the key-value file at path in
// target. A file left with nothing in it leaves the environment.
func (a *App) DeleteVariable(ctx context.Context, target EnvironmentTarget, path, key string) (err error) {
	defer apperr.NormalizeInto(&err)
	_, err = a.changeVariables(ctx, target, path, OpDelete, func(doc *dotenv.Document) error {
		if _, ok := doc.Values()[key]; !ok {
			return errNoChange
		}
		doc.Unset(key)
		return nil
	})
	return err
}

// SetVariables sets the variables of set and removes those of unset in the
// key-value file at path in target, creating the file if the environment has
// none there.
func (a *App) SetVariables(ctx context.Context, target EnvironmentTarget, path string, set map[string]string, unset []string) (result *VariablesResult, err error) {
	defer apperr.NormalizeInto(&err)
	if len(set) == 0 && len(unset) == 0 {
		return nil, apperr.New(apperr.CodeInvalidArgument, "name the variables to change", nil)
	}
	for _, key := range unset {
		if _, both := set[key]; both {
			return nil, apperr.New(apperr.CodeInvalidArgument, "a variable is both set and unset", nil)
		}
	}
	for _, key := range append(slices.Collect(maps.Keys(set)), unset...) {
		if err := validateVariableName(key); err != nil {
			return nil, err
		}
	}
	// OpAdd: an environment nobody wrote yet starts with this file.
	var missing []string
	result, err = a.changeVariables(ctx, target, path, OpAdd, func(doc *dotenv.Document) error {
		before := doc.Values()
		changed := false
		missing = missing[:0]
		for _, key := range slices.Sorted(maps.Keys(set)) {
			if old, ok := before[key]; ok && old == set[key] {
				continue
			}
			if err := doc.Set(key, set[key]); err != nil {
				return err
			}
			changed = true
		}
		for _, key := range unset {
			if _, ok := before[key]; !ok {
				missing = append(missing, key)
				continue
			}
			doc.Unset(key)
			changed = true
		}
		if !changed {
			return errNoChange
		}
		return nil
	})
	if result != nil {
		result.Missing = append(result.Missing, missing...)
	}
	return result, err
}

func validateVariableName(key string) error {
	if !dotenv.ValidName(key) {
		return apperr.New(apperr.CodeVariableNameInvalid, "not a variable name", apperr.Params{paramKey: strconv.QuoteToASCII(key)})
	}
	return nil
}

// FileVariables are the variables of the key-value file at path, or nil.
func (s *WorkspaceSnapshot) FileVariables(path string) map[string]string {
	for _, f := range s.Variables {
		if f.Path == path {
			return f.Variables
		}
	}
	return nil
}
