package app

import (
	"context"
	"encoding/base64"
	"fmt"
	"strings"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/opencontainers/go-digest"
)

type PulledSecrets struct {
	Environment string
	Output      string
	Secrets     map[string]string
	Files       []EnvironmentFile

	workspace, resource string
	files               map[string][]byte
	heads               []digest.Digest // the revisions that hold files
	secretsErr          error           // why Secrets is empty: the .env is not one enbu can read
}

// Variables are the variables of the environment's .env file at path.
func (p *PulledSecrets) Variables(path string) (map[string]string, error) {
	data, ok := p.files[path]
	if !ok {
		return nil, apperr.New(apperr.CodeFileMissing, fmt.Sprintf("file %s is not in the environment", path), apperr.Params{"path": path})
	}
	return variablesOf(map[string]string{fileKey(path): base64.StdEncoding.EncodeToString(data)}, path)
}

func (a *App) PullSecretsData(ctx context.Context, env string) (result *PulledSecrets, err error) {
	defer apperr.NormalizeInto(&err)

	result, err = a.pullSecretsData(ctx, env, true)
	if err == nil {
		err = result.secretsErr
	}
	if err != nil {
		return nil, err
	}
	return result, nil
}

// PullSecrets returns env's .env file as the environment holds it.
func (a *App) PullSecrets(ctx context.Context, env string) (data []byte, output string, count int, err error) {
	defer apperr.NormalizeInto(&err)

	result, err := a.pullSecretsData(ctx, env, true)
	if err == nil {
		err = result.secretsErr
	}
	if err != nil {
		return nil, "", 0, err
	}
	return result.files[result.Output], result.Output, len(result.Secrets), nil
}

func (a *App) pullSecretsData(ctx context.Context, env string, emitDone bool) (*PulledSecrets, error) {
	s, resolved, err := a.openEnvironment(ctx, env)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	a.emitStepProgress(opPull, stepPullSecrets, statusStart)
	a.emitStepProgress(opPull, stepDecrypt, statusStart)
	read, err := s.readResource(ctx, s.resource(resolved.Name), nil, true)
	if err != nil {
		return nil, fmt.Errorf("pulling secrets: %w", err)
	}
	if err := conflictError(read.conflicts); err != nil {
		return nil, err
	}
	files, err := filesOf(read.secrets)
	if err != nil {
		return nil, err
	}
	// A .env that is not one enbu can read has no variables, and a pull
	// still saves it as the file it is.
	secrets, secretsErr := variablesOf(read.secrets, resolved.Output)
	if emitDone {
		a.emitStepProgress(opPull, stepDecrypt, statusDone)
	}
	return &PulledSecrets{
		Environment: resolved.Name, Output: resolved.Output, Secrets: secrets, Files: fileInfos(files),
		workspace: s.workspace, resource: s.resource(resolved.Name), files: files, heads: read.parents(), secretsErr: secretsErr,
	}, nil
}

func (a *App) PullSecretsToFile(ctx context.Context, env string) (err error) {
	defer apperr.NormalizeInto(&err)
	written, err := a.PullSecretsToFileWith(ctx, env, false)
	if err != nil {
		return err
	}
	for _, message := range written.Messages() {
		a.emit(message)
	}
	return nil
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
	return out
}

// PullSecretsToFileWith writes every file of the environment, new paths
// included, without asking: for callers that already know they want them.
// A file changed here or not written by enbu is replaced only with replace.
func (a *App) PullSecretsToFileWith(ctx context.Context, env string, replace bool) (written *WrittenFile, err error) {
	defer apperr.NormalizeInto(&err)
	return a.pullToFolder(ctx, env, PullOptions{Replace: replace, ConfirmAll: true})
}

// PullToFolder writes the environment's files into the workspace's folder
// (see writeFiles), asking about new paths through opts.
func (a *App) PullToFolder(ctx context.Context, env string, opts PullOptions) (written *WrittenFile, err error) {
	defer apperr.NormalizeInto(&err)
	return a.pullToFolder(ctx, env, opts)
}

func (a *App) pullToFolder(ctx context.Context, env string, opts PullOptions) (*WrittenFile, error) {
	result, err := a.pullSecretsData(ctx, env, false)
	if err != nil {
		return nil, err
	}
	a.emitStepProgress(opPull, stepWrite, statusStart)
	files, err := a.writeFiles(ctx, result.workspace, result.resource, result.files, result.heads, opts)
	if err != nil {
		return nil, err
	}
	a.emitStepProgress(opPull, stepWrite, statusDone)
	return &WrittenFile{Output: result.Output, Count: len(result.Secrets), Files: *files}, nil
}
