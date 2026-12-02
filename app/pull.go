package app

import (
	"context"
	"encoding/base64"
	"fmt"
	"strings"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/opencontainers/go-digest"
)

type PulledEnvironment struct {
	Environment string
	Output      string
	Variables   map[string]string
	Files       []EnvironmentFile

	workspace, resource string
	files               map[string][]byte
	heads               []digest.Digest // the revisions that hold files
	variablesErr        error           // why Secrets is empty: the .env is not one enbu can read
}

// FileVariables are the variables of the environment's .env file at path.
func (p *PulledEnvironment) FileVariables(path string) (map[string]string, error) {
	data, ok := p.files[path]
	if !ok {
		return nil, apperr.New(apperr.CodeFileMissing, fmt.Sprintf("file %s is not in the environment", path), apperr.Params{"path": path})
	}
	return envContent{fileKey(path): base64.StdEncoding.EncodeToString(data)}.variables(path)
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
	read, err := s.readResource(ctx, s.resource(resolved.Name), nil, true)
	if err != nil {
		return nil, fmt.Errorf("reading the environment: %w", err)
	}
	if err := conflictError(read.conflicts); err != nil {
		return nil, err
	}
	files, err := read.content.files()
	if err != nil {
		return nil, err
	}
	// A .env that is not one enbu can read has no variables, and a pull
	// still saves it as the file it is.
	vars, varsErr := read.content.variables(resolved.Output)
	if emitDone {
		a.emitStepProgress(OpPull, StepDecrypt, StepDone)
	}
	return &PulledEnvironment{
		Environment: resolved.Name, Output: resolved.Output, Variables: vars, Files: fileInfos(files),
		workspace: s.workspace, resource: s.resource(resolved.Name), files: files, heads: read.parents(), variablesErr: varsErr,
	}, nil
}

// WrittenFile describes what a pull wrote.
type WrittenFile struct {
	Output string `json:"output"` // the environment's .env file
	Count  int    `json:"count"`  // its variables
	// Files is what the pull did with the environment's files, its .env
	// file among them.
	Files FilesWritten `json:"files"`
}

// Messages tells the user what the pull did.
func (w *WrittenFile) Messages() []string {
	var out []string
	if len(w.Files.Written) > 0 {
		out = append(out, fmt.Sprintf("Wrote %d file(s): %s", len(w.Files.Written), strings.Join(w.Files.Written, ", ")))
	}
	if len(w.Files.Removed) > 0 {
		out = append(out, fmt.Sprintf("Removed %d file(s) no longer in the environment: %s", len(w.Files.Removed), strings.Join(w.Files.Removed, ", ")))
	}
	if len(w.Files.Blocked) > 0 {
		out = append(out, fmt.Sprintf("Did not replace %d file(s) changed here or not written by enbu: %s (pull --replace overwrites them)", len(w.Files.Blocked), strings.Join(w.Files.Blocked, ", ")))
	}
	if len(w.Files.Pending) > 0 {
		out = append(out, fmt.Sprintf("Not written yet, waiting for your confirmation: %s (pull --yes saves them)", strings.Join(w.Files.Pending, ", ")))
	}
	return append(out, WarningMessages(w.Files.Warnings)...)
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
