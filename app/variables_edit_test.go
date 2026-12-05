package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/enbu-net/enbu/pkg/apperr"
)

// Any file that reads as KEY=VALUE lines is a key-value file, whatever its
// name; a file that does not is not offered.
func TestKeyValueFilesAreFoundByContent(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a := newTestApp(t, "owner", "repo", "default", mustKeyPair(t), nil)
	for path, data := range map[string]string{
		"config/app.conf": "# app\nPORT=8080\n",
		"certs/ca.pem":    "-----BEGIN CERTIFICATE-----\nabc\n",
	} {
		if err := a.AddFile(ctx, Env("default"), path, []byte(data)); err != nil {
			t.Fatal(err)
		}
	}
	snapshot, err := a.ReadWorkspace(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Variables) != 1 || snapshot.Variables[0].Path != "config/app.conf" || snapshot.FileVariables("config/app.conf")["PORT"] != "8080" {
		t.Fatalf("variables = %+v", snapshot.Variables)
	}
	if snapshot.Output != ".env" {
		t.Fatalf("output = %q", snapshot.Output)
	}
}

// Variables of any key-value file change one by one, keeping its comments.
func TestVariablesOfAnyKeyValueFile(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a := newTestApp(t, "owner", "repo", "default", mustKeyPair(t), nil)
	const path = "config/app.conf"
	if err := a.AddFile(ctx, Env("default"), path, []byte("# app\nPORT=8080\n")); err != nil {
		t.Fatal(err)
	}
	if err := a.AddVariable(ctx, Env("default"), path, "HOST", "example.test"); err != nil {
		t.Fatal(err)
	}
	if err := a.AddVariable(ctx, Env("default"), path, "PORT", "1"); !apperr.Is(err, apperr.CodeVariableExists) {
		t.Fatalf("adding an existing variable: %v", err)
	}
	if err := a.EditVariable(ctx, Env("default"), path, "PORT", "9090"); err != nil {
		t.Fatal(err)
	}
	if err := a.EditVariable(ctx, Env("default"), path, "MISSING", "x"); !apperr.Is(err, apperr.CodeVariableMissing) {
		t.Fatalf("editing a missing variable: %v", err)
	}
	result, err := a.SetVariables(ctx, Env("default"), path, map[string]string{"MODE": "prod"}, []string{"HOST"})
	if err != nil || result.Path != path {
		t.Fatalf("set: %+v, %v", result, err)
	}
	got, err := a.ListVariables(ctx, "default", path)
	if err != nil || len(got) != 2 || got["PORT"] != "9090" || got["MODE"] != "prod" {
		t.Fatalf("variables = %v, %v", got, err)
	}
	files := pulledFiles(t, a)
	if string(files[path]) != "# app\nPORT=\"9090\"\nMODE=\"prod\"\n" {
		t.Fatalf("file = %q", files[path])
	}
	if got, _ := a.ListVariables(ctx, "default", ""); len(got) != 0 {
		t.Fatalf("the .env file changed too: %v", got)
	}
}

// A file that is not KEY=VALUE lines refuses variable changes, and so does a
// path enbu would not write.
func TestVariablesRefuseOtherFilesAndPaths(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a := newTestApp(t, "owner", "repo", "default", mustKeyPair(t), nil)
	if err := a.AddFile(ctx, Env("default"), "ca.pem", []byte("-----BEGIN CERTIFICATE-----\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := a.SetVariables(ctx, Env("default"), "ca.pem", map[string]string{"A": "1"}, nil); !apperr.Is(err, apperr.CodeOutputUnreadable) {
		t.Fatalf("a certificate took a variable: %v", err)
	}
	for _, path := range []string{"../outside.env", ".git/config", "enbu.toml"} {
		if _, err := a.SetVariables(ctx, Env("default"), path, map[string]string{"A": "1"}, nil); !apperr.Is(err, apperr.CodeFilePathInvalid) {
			t.Fatalf("%s: %v", path, err)
		}
	}
	if _, err := a.SetVariables(ctx, Env("default"), "app.env", map[string]string{"A:B": "1"}, nil); !apperr.Is(err, apperr.CodeVariableNameInvalid) {
		t.Fatalf("invalid name: %v", err)
	}
	if _, err := a.SetVariables(ctx, Env("default"), "app.env", nil, nil); !apperr.Is(err, apperr.CodeInvalidArgument) {
		t.Fatalf("nothing to change: %v", err)
	}
	// Setting and unsetting one key is refused whether or not it exists.
	if _, err := a.SetVariables(ctx, Env("default"), "app.env", map[string]string{"A": "1"}, []string{"A"}); !apperr.Is(err, apperr.CodeInvalidArgument) {
		t.Fatalf("set and unset at once: %v", err)
	}
}

// The copy here follows a change only while it holds what enbu last wrote: a
// copy changed here stays, and a path never saved here is not created.
func TestVariableChangeUpdatesAnUnchangedCopy(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a := newTestApp(t, "owner", "repo", "default", mustKeyPair(t), nil)
	const path = "app.env"
	if _, err := a.SetVariables(ctx, Env("default"), path, map[string]string{"A": "1"}, nil); err != nil {
		t.Fatal(err)
	}
	local := filepath.Join(a.RepositoryDir, path)
	if _, err := os.Stat(local); !os.IsNotExist(err) {
		t.Fatalf("a path never saved here was written: %v", err)
	}
	if _, err := a.PullToFolder(ctx, "default", PullOptions{ConfirmAll: true}); err != nil {
		t.Fatal(err)
	}
	result, err := a.SetVariables(ctx, Env("default"), path, map[string]string{"B": "2"}, nil)
	if err != nil || !result.Local {
		t.Fatalf("set: %+v, %v", result, err)
	}
	if b, _ := os.ReadFile(local); string(b) != "A=\"1\"\nB=\"2\"\n" {
		t.Fatalf("copy here = %q", b)
	}
	if err := os.WriteFile(local, []byte("A=\"1\"\nB=\"2\"\nMINE=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	result, err = a.SetVariables(ctx, Env("default"), path, map[string]string{"C": "3"}, nil)
	if err != nil || result.Local {
		t.Fatalf("set over a change here: %+v, %v", result, err)
	}
	if b, _ := os.ReadFile(local); string(b) != "A=\"1\"\nB=\"2\"\nMINE=1\n" {
		t.Fatalf("a change here was replaced: %q", b)
	}
}

// Removing the last variable takes the file out of the environment, and an
// unchanged copy here goes with it.
func TestRemovingTheLastVariableRemovesTheFile(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a := newTestApp(t, "owner", "repo", "default", mustKeyPair(t), nil)
	const path = "app.env"
	if _, err := a.SetVariables(ctx, Env("default"), path, map[string]string{"A": "1"}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := a.PullToFolder(ctx, "default", PullOptions{ConfirmAll: true}); err != nil {
		t.Fatal(err)
	}
	result, err := a.SetVariables(ctx, Env("default"), path, nil, []string{"A"})
	if err != nil || !result.Local {
		t.Fatalf("unset: %+v, %v", result, err)
	}
	if _, err := os.Stat(filepath.Join(a.RepositoryDir, path)); !os.IsNotExist(err) {
		t.Fatalf("copy here stayed: %v", err)
	}
	if files := pulledFiles(t, a); len(files) != 0 {
		t.Fatalf("environment still holds %v", files)
	}
}

// pulledFiles are the files of a's default environment as stored.
func pulledFiles(t *testing.T, a *App) map[string][]byte {
	t.Helper()
	ctx := context.Background()
	s, resolved, err := a.openEnvironment(ctx, "default")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	read, err := s.readResource(ctx, s.resource(resolved.Name), true)
	if err != nil {
		t.Fatal(err)
	}
	files, err := read.content.Files()
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// An environment nobody wrote yet has no variables: editing one says so, as
// it would in one that has a revision.
func TestEditingAVariableOfAnUnwrittenEnvironment(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a := newTestApp(t, "owner", "repo", "default", mustKeyPair(t), nil)
	if err := a.EditVariable(ctx, Env("default"), "", "MISSING", "x"); !apperr.Is(err, apperr.CodeVariableMissing) {
		t.Fatalf("editing a variable of an unwritten environment: %v", err)
	}
}
