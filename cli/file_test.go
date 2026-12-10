package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/apperr"
)

func secretsOf(t *testing.T, a interface {
	ListVariables(ctx context.Context, env, path string) (map[string]string, error)
}) map[string]string {
	t.Helper()
	got, err := a.ListVariables(context.Background(), "default", "")
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func run(t *testing.T, a *app.App, in string, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	return runOn(t, a, false, in, args...)
}

// runAtTerminal is run with a person at a terminal answering in.
func runAtTerminal(t *testing.T, a *app.App, in string, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	return runOn(t, a, true, in, args...)
}

func runOn(t *testing.T, a *app.App, tty bool, in string, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	var out, errOut bytes.Buffer
	cmd := New("test", a, Process{Dir: a.RepositoryDir})
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	cmd.SetIn(strings.NewReader(in))
	if tty {
		cmd.SetIn(ttyReader{strings.NewReader(in)})
		cmd.SetErr(ttyWriter{&errOut})
	}
	cmd.SetArgs(args)
	err = cmd.Execute()
	return out.String(), errOut.String(), err
}

// The whole round: add a file, see it in status, change it, push the change
// after confirming the list, and stop sharing it.
func TestAddStatusPushAndRm(t *testing.T) {
	t.Parallel()
	a, _ := newSeededApp(t, nil)
	a.DataDir = t.TempDir()
	dir := a.RepositoryDir
	if err := os.MkdirAll(filepath.Join(dir, "certs"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{".env": "API_KEY=one\n", "certs/server.pem": "cert"} {
		if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(name)), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := run(t, a, "", "add", ".env", filepath.Join("certs", "server.pem")); err != nil {
		t.Fatalf("add: %v", err)
	}
	if got := secretsOf(t, a); got["API_KEY"] != "one" {
		t.Fatalf("variables = %v", got)
	}
	if _, _, err := run(t, a, "", "add", filepath.Join(t.TempDir(), "outside.pem")); !apperr.Is(err, apperr.CodeInvalidArgument) {
		t.Fatalf("a file outside the folder = %v", err)
	}
	out, _, err := run(t, a, "", "status")
	if err != nil || !strings.Contains(out, ".env") || !strings.Contains(out, "up to date") {
		t.Fatalf("status = %q, %v", out, err)
	}

	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("API_KEY=two\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, _, _ := run(t, a, "", "status"); !strings.Contains(out, "changed here") {
		t.Fatalf("status after a change = %q", out)
	}
	if out, _, err := run(t, a, "", "diff"); err != nil || !strings.Contains(out, "API_KEY  changed here") || strings.Contains(out, "two") {
		t.Fatalf("diff = %q, %v", out, err)
	}
	// Without a terminal push asks for --yes; on one it lists and asks.
	if _, _, err := run(t, a, "", "push"); !apperr.Is(err, apperr.CodeInvalidArgument) {
		t.Fatalf("push without a terminal = %v", err)
	}
	_, stderr, err := runAtTerminal(t, a, "n\n", "push")
	if err != nil || !strings.Contains(stderr, ".env") || strings.Contains(stderr, "certs/server.pem\n") {
		t.Fatalf("push list = %q, %v", stderr, err)
	}
	if got := secretsOf(t, a); got["API_KEY"] != "one" {
		t.Fatalf("a declined push sent %v", got)
	}
	if _, _, err := runAtTerminal(t, a, "y\n", "push"); err != nil {
		t.Fatal(err)
	}
	if got := secretsOf(t, a); got["API_KEY"] != "two" {
		t.Fatalf("pushed = %v", got)
	}

	if _, _, err := run(t, a, "", "rm", filepath.Join("certs", "server.pem")); err != nil {
		t.Fatal(err)
	}
	if files, _ := a.ListFiles(context.Background(), "default"); len(files) != 1 || files[0].Path != ".env" {
		t.Fatalf("after rm = %v", files)
	}
	if _, err := os.Stat(filepath.Join(dir, "certs", "server.pem")); err != nil {
		t.Fatalf("rm deleted the copy here: %v", err)
	}
	out, _, err = run(t, a, "", "--json", "status")
	if err != nil || !strings.Contains(out, `"state":"synced"`) || strings.Contains(out, "server.pem") {
		t.Fatalf("json status = %q, %v", out, err)
	}
}

// run --file takes another .env of the environment.
func TestRunTakesVariablesFromANamedFile(t *testing.T) {
	t.Parallel()
	a, _ := newSeededApp(t, map[string]string{"FROM_ENV": "default"})
	a.DataDir = t.TempDir()
	if err := a.AddFile(context.Background(), app.Env("default"), ".env.local", []byte("FROM_LOCAL=yes\n")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := run(t, a, "", "run", "--file", ".env.missing", "--", "true"); !apperr.Is(err, apperr.CodeFileMissing) {
		t.Fatalf("missing file = %v", err)
	}
	result, err := a.PullEnvironment(context.Background(), "default")
	if err != nil {
		t.Fatal(err)
	}
	vars, err := result.FileVariables(".env.local")
	if err != nil || vars["FROM_LOCAL"] != "yes" || vars["FROM_ENV"] != "" {
		t.Fatalf("variables = %v, %v", vars, err)
	}
}

func TestPullAsksOnATerminalBeforeSavingNewFiles(t *testing.T) {
	t.Parallel()
	a, _ := newSeededApp(t, nil)
	a.DataDir = t.TempDir()
	if err := a.AddFile(context.Background(), app.Env("default"), "config/app.json", []byte("{}")); err != nil {
		t.Fatal(err)
	}
	for _, answer := range []string{"n\n", "y\n"} {
		var stderr bytes.Buffer
		cmd := NewWithApp("test", a)
		cmd.SetErr(ttyWriter{&stderr})
		cmd.SetIn(ttyReader{strings.NewReader(answer)})
		cmd.SetArgs([]string{"pull"})
		if err := cmd.Execute(); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(stderr.String(), "config/app.json") {
			t.Fatalf("no question:\n%s", stderr.String())
		}
		_, err := os.Stat(filepath.Join(a.RepositoryDir, "config", "app.json"))
		if (answer == "y\n") == os.IsNotExist(err) {
			t.Fatalf("answer %q: stat = %v", answer, err)
		}
	}
}

// A push in an environment that shares no file yet says how to start.
func TestPushWithoutFilesPointsAtAdd(t *testing.T) {
	t.Parallel()
	a, _ := newSeededApp(t, nil)
	a.DataDir = t.TempDir()
	_, errOut, err := runAtTerminal(t, a, "", "push")
	if err != nil || !strings.Contains(errOut, "Share one with: enbu add .env") {
		t.Fatalf("push = %q, %v", errOut, err)
	}
}
