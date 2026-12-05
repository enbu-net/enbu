package app

import (
	"context"
	"encoding/base64"
	"fmt"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/environment"
	"github.com/opencontainers/go-digest"
)

type PulledEnvironment struct {
	Environment string
	Output      string
	Variables   map[string]string
	Files       []EnvironmentFile

	workspace, resource string
	genesis             string // the trust root the environment was read under
	files               map[string][]byte
	heads               []digest.Digest // the revisions that hold files
	variablesErr        error           // why Secrets is empty: the .env is not one enbu can read
}

// FileVariables are the variables of the environment's .env file at path.
func (p *PulledEnvironment) FileVariables(path string) (map[string]string, error) {
	data, ok := p.files[path]
	if !ok {
		return nil, apperr.New(apperr.CodeFileMissing, fmt.Sprintf("file %s is not in the environment", path), apperr.Params{paramPath: path})
	}
	return environment.Content{environment.FileKey(path): base64.StdEncoding.EncodeToString(data)}.Variables(path)
}

func (a *App) PullEnvironment(ctx context.Context, env string) (result *PulledEnvironment, err error) {
	defer apperr.NormalizeInto(&err)

	result, err = a.pullEnvironment(ctx, env, true)
	if err == nil {
		err = result.variablesErr
	}
	if err != nil {
		return nil, err
	}
	return result, nil
}

// PullDotEnv returns env's .env file as the environment holds it.
func (a *App) PullDotEnv(ctx context.Context, env string) (data []byte, output string, count int, err error) {
	defer apperr.NormalizeInto(&err)

	result, err := a.pullEnvironment(ctx, env, true)
	if err == nil {
		err = result.variablesErr
	}
	if err != nil {
		return nil, "", 0, err
	}
	return result.files[result.Output], result.Output, len(result.Variables), nil
}

func (a *App) pullEnvironment(ctx context.Context, env string, emitDone bool) (*PulledEnvironment, error) {
	s, resolved, err := a.openEnvironment(ctx, env)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	a.emitStepProgress(OpPull, StepFetch, StepStart)
	a.emitStepProgress(OpPull, StepDecrypt, StepStart)
	read, err := s.readResource(ctx, s.resource(resolved.Name), true)
	if err != nil {
		return nil, fmt.Errorf("reading the environment: %w", err)
	}
	if err := conflictError(read.conflicts); err != nil {
		return nil, err
	}
	files, err := read.content.Files()
	if err != nil {
		return nil, err
	}
	// A .env that is not one enbu can read has no variables, and a pull
	// still saves it as the file it is.
	output := fileIn(read.content, resolved.Output, resolved.Output)
	vars, varsErr := read.content.Variables(output)
	if emitDone {
		a.emitStepProgress(OpPull, StepDecrypt, StepDone)
	}
	return &PulledEnvironment{
		Environment: resolved.Name, Output: output, Variables: vars, Files: fileInfos(files),
		workspace: s.workspace, genesis: s.cfg.ControlGenesis, resource: s.resource(resolved.Name), files: files, heads: read.parents(), variablesErr: varsErr,
	}, nil
}

type WrittenFile struct {
	Output string `json:"output"` // the environment's .env file
	Count  int    `json:"count"`  // its variables
	// Files is what the pull did with the environment's files, its .env
	// file among them.
	Files FilesWritten `json:"files"`
}

// PullToFolder writes the environment's files into the workspace's folder
// (see writeFiles), asking about new paths through opts.
func (a *App) PullToFolder(ctx context.Context, env string, opts PullOptions) (written *WrittenFile, err error) {
	defer apperr.NormalizeInto(&err)
	return a.pullToFolder(ctx, env, opts)
}

func (a *App) pullToFolder(ctx context.Context, env string, opts PullOptions) (*WrittenFile, error) {
	result, err := a.pullEnvironment(ctx, env, false)
	if err != nil {
		return nil, err
	}
	a.emitStepProgress(OpPull, StepWrite, StepStart)
	files, err := a.writeFiles(ctx, result.workspace, result.resource, result.files, result.heads, opts)
	if err != nil {
		return nil, err
	}
	a.emitStepProgress(OpPull, StepWrite, StepDone)
	return &WrittenFile{Output: result.Output, Count: len(result.Variables), Files: *files}, nil
}
