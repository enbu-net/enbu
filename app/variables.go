package app

import (
	"context"
	"encoding/base64"
	"errors"
	"os"

	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/dotenv"
	"github.com/enbu-net/enbu/pkg/environment"
	"github.com/opencontainers/go-digest"
)

// VariablesResult is what a change of variables did here besides the
// environment.
type VariablesResult struct {
	Path string `json:"path"`
	// Local says whether the copy here now holds the environment's file: it
	// is updated only while it holds what enbu last wrote, so a change made
	// here is never lost, and a path this device never saved is not created.
	Local bool `json:"local"`
	// Absent says there is no copy here at all: this device never saved the
	// file, or it was deleted here.
	Absent bool `json:"absent"`
	// Dropped says the environment no longer has the file: its last
	// variable was removed.
	Dropped bool `json:"dropped"`
	// Missing are the variables asked to be removed that the file did not
	// have.
	Missing []string `json:"missing"`
	// Warnings are what went wrong here without failing the change.
	Warnings []Warning `json:"warnings"`
}

// changeVariables is changeEnvironment for the variables of the key-value
// file at path (the environment's .env file when empty), and then brings the
// copy here up to date (updateLocalCopy).
func (a *App) changeVariables(ctx context.Context, target EnvironmentTarget, path string, op Operation, edit func(*dotenv.Document) error) (*VariablesResult, error) {
	s, resolved, reopen, err := a.openTarget(ctx, target)
	if err != nil {
		return nil, err
	}
	if path, err = variablePath(path, resolved); err != nil {
		s.Close()
		return nil, err
	}
	workspace, resource := s.workspace, s.resource(resolved.Name)
	var final string
	// A rename that lands during the write moves the file; the copy here
	// keeps its old name, so it is not updated until the next pull saves the
	// file under the new one, as for any rename.
	asked := path
	heads, err := a.changeResource(ctx, s, reopen, writeRequest{resource: resource, op: op, change: func(content environment.Content) error {
		path = fileIn(content, asked, resolved.Output)
		err := content.EditVariables(path, edit)
		final = content[environment.FileKey(path)]
		return err
	}})
	if err != nil {
		return nil, err
	}
	result := &VariablesResult{Path: path, Dropped: final == "", Missing: []string{}, Warnings: []Warning{}}
	err = a.updateLocalState(ctx, workspace, func(local *config.LocalConfig) error {
		return a.withFolder(func(root *os.Root) error {
			record := localFiles(local, resource)
			_, known := record[path]
			result.Absent = !known || !regularFile(root, path)
			result.Local, result.Warnings = updateLocalCopy(root, record, path, final, heads)
			return nil
		})
	})
	return result, err
}

// updateLocalCopy writes encoded, the environment's file at path now (empty
// when it left the environment), over the copy here, and records it, when
// the copy holds what enbu last wrote there. It reports whether the copy now
// holds the environment's file.
func updateLocalCopy(root *os.Root, record map[string]config.FileRecord, path, encoded string, heads []digest.Digest) (bool, []Warning) {
	rec, known := record[path]
	if !known || !regularFile(root, path) {
		return false, []Warning{}
	}
	if encoded == "" {
		removed, err := removeWritten(root, path, rec.Digest)
		if err != nil {
			return false, []Warning{pathWarning(WarningRemove, "remove", path, err)}
		}
		if removed {
			delete(record, path)
		}
		return removed, []Warning{}
	}
	data, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return false, []Warning{}
	}
	if _, err := writeFile(root, path, data, rec.Digest, false); err != nil {
		if errors.Is(err, errFileInTheWay) {
			return false, []Warning{}
		}
		return false, []Warning{pathWarning(WarningWriteBack, "write", path, err)}
	}
	record[path] = config.FileRecord{Digest: environment.FileDigest(data), Base: digestStrings(heads)}
	return true, []Warning{}
}

// fileIn is the file at path in content. The environment's own .env file is
// named after the environment, and a rename that lands while a write runs
// renames it, so a write to it edits whatever content names it now.
func fileIn(content environment.Content, path, output string) string {
	if path == output {
		return content.Output()
	}
	return path
}
