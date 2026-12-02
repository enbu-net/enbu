package cli

import (
	"bytes"
	"context"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/app"
)

// switchApp is a founded workspace with the given environments besides
// "default", run from its repository directory.
func switchApp(t *testing.T, envs ...string) *app.App {
	t.Helper()
	a, _ := newSeededApp(t, nil)
	t.Chdir(a.RepositoryDir)
	for _, env := range envs {
		if err := a.CreateEnvironment(context.Background(), env); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.SwitchEnvironment(context.Background(), "default"); err != nil {
		t.Fatal(err)
	}
	return a
}

func runSwitch(t *testing.T, a *app.App, args ...string) error {
	t.Helper()
	cmd := NewWithApp("test", a)
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true
	cmd.SetArgs(append([]string{"switch"}, args...))
	return cmd.Execute()
}

func envNames(t *testing.T, a *app.App) []string {
	t.Helper()
	envs, err := a.ListEnvironments(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range envs {
		names = append(names, e.Name)
	}
	return names
}

func current(t *testing.T, a *app.App) string {
	t.Helper()
	env, err := a.CurrentEnvironment(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return env
}

func TestSwitchCreate(t *testing.T) { //nolint:paralleltest // changes the working directory
	a := switchApp(t)
	before, err := os.ReadFile("enbu.toml")
	if err != nil {
		t.Fatal(err)
	}
	if err := runSwitch(t, a, "-c", "staging"); err != nil {
		t.Fatalf("switch -c staging: %v", err)
	}
	if !slices.Contains(envNames(t, a), "staging") || current(t, a) != "staging" {
		t.Fatalf("environments %v, current %q", envNames(t, a), current(t, a))
	}
	// Environments live in storage: enbu.toml stays as it was.
	if after, _ := os.ReadFile("enbu.toml"); string(after) != string(before) {
		t.Fatalf("creating changed enbu.toml:\n%s", after)
	}
}

func TestSwitchToExisting(t *testing.T) { //nolint:paralleltest // changes the working directory
	a := switchApp(t, "staging")
	if err := runSwitch(t, a, "staging"); err != nil {
		t.Fatalf("switch staging: %v", err)
	}
	if got := current(t, a); got != "staging" {
		t.Fatalf("current = %q, want staging", got)
	}
}

func TestSwitchNonExistent(t *testing.T) { //nolint:paralleltest // changes the working directory
	a := switchApp(t)
	if err := runSwitch(t, a, "prod"); err == nil {
		t.Fatal("expected error for non-existent env")
	}
}

func TestSwitchPrevious(t *testing.T) { //nolint:paralleltest // changes the working directory
	a := switchApp(t, "staging")
	if err := runSwitch(t, a, "staging"); err != nil {
		t.Fatalf("switch staging: %v", err)
	}
	if err := runSwitch(t, a, "-"); err != nil {
		t.Fatalf("switch -: %v", err)
	}
	if got := current(t, a); got != "default" {
		t.Fatalf("current = %q, want default", got)
	}
}

func TestSwitchDelete(t *testing.T) { //nolint:paralleltest // changes the working directory
	a := switchApp(t, "staging")
	if err := runSwitch(t, a, "-d", "staging"); err != nil {
		t.Fatalf("switch -d staging: %v", err)
	}
	if slices.Contains(envNames(t, a), "staging") {
		t.Fatal("staging is still listed")
	}
}

func TestSwitchDeleteCurrentFails(t *testing.T) { //nolint:paralleltest // changes the working directory
	a := switchApp(t)
	if err := runSwitch(t, a, "-d", "default"); err == nil {
		t.Fatal("expected error when deleting current env")
	}
}

func TestSwitchList(t *testing.T) { //nolint:paralleltest // changes the working directory
	a := switchApp(t, "staging")
	var buf bytes.Buffer
	cmd := NewWithApp("test", a)
	cmd.SetOut(&buf)
	cmd.SetArgs([]string{"switch", "--list"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("switch --list: %v", err)
	}
	out := buf.String()
	if !strings.Contains(out, "default") || !strings.Contains(out, "staging") {
		t.Fatalf("list = %q", out)
	}
}

func TestSwitchMove(t *testing.T) { //nolint:paralleltest // changes the working directory
	a := switchApp(t, "dev")
	if err := runSwitch(t, a, "-m", "dev", "development"); err != nil {
		t.Fatalf("switch -m dev development: %v", err)
	}
	names := envNames(t, a)
	if slices.Contains(names, "dev") || !slices.Contains(names, "development") {
		t.Fatalf("environments after rename: %v", names)
	}
}

func TestSwitchRejectsTwoArgs(t *testing.T) { //nolint:paralleltest // changes the working directory
	a := switchApp(t)
	if err := runSwitch(t, a, "default", "extra"); err == nil {
		t.Fatal("expected error when two positional args given")
	}
}
