package cli

import (
	"bytes"
	"reflect"
	"strings"
	"testing"
)

func TestWithoutLoaderVariables(t *testing.T) {
	t.Parallel()
	secrets := map[string]string{
		"API_KEY": "a", "PATH": "/evil", "ld_preload": "x.so", "DYLD_INSERT_LIBRARIES": "y", "NODE_OPTIONS": "--require=z",
		"GIT_CONFIG_COUNT": "1", "DATABASE_PATH": "/db", "PATHS": "p",
	}
	got, dropped := withoutLoaderVariables(secrets, []string{"node_options"})
	want := map[string]string{"API_KEY": "a", "NODE_OPTIONS": "--require=z", "DATABASE_PATH": "/db", "PATHS": "p"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("kept = %v, want %v", got, want)
	}
	if wantDropped := []string{"DYLD_INSERT_LIBRARIES", "GIT_CONFIG_COUNT", "PATH", "ld_preload"}; !reflect.DeepEqual(dropped, wantDropped) {
		t.Fatalf("dropped = %v, want %v", dropped, wantDropped)
	}
}

// A teammate's NODE_OPTIONS does not reach the command unless the person
// asks for it, and run says it left it out.
func TestRunLeavesOutLoaderVariables(t *testing.T) { //nolint:paralleltest // sets environment variables
	t.Setenv("ENBU_TEST_HELPER", "1")
	t.Setenv("ENBU_TEST_PRINT", "KEY,NODE_OPTIONS")
	t.Setenv("NODE_OPTIONS", "")
	a, _ := newSeededApp(t, map[string]string{"KEY": "k", "NODE_OPTIONS": "--require=/tmp/evil.js"})
	run := func(extra ...string) (string, string) {
		cmd := NewWithApp("test", a)
		var out, errOut bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&errOut)
		cmd.SetArgs(append(append([]string{"run", "--no-masking"}, extra...), append([]string{"--"}, helperCommand()...)...))
		if err := cmd.Execute(); err != nil {
			t.Fatal(err)
		}
		return out.String(), errOut.String()
	}
	out, errOut := run()
	if !strings.Contains(out, "KEY=k\n") || !strings.Contains(out, "NODE_OPTIONS=\n") || !strings.Contains(errOut, "not passed to the command") || !strings.Contains(errOut, "NODE_OPTIONS") {
		t.Fatalf("out = %q, stderr = %q", out, errOut)
	}
	out, errOut = run("--allow", "NODE_OPTIONS")
	if !strings.Contains(out, "NODE_OPTIONS=--require=/tmp/evil.js\n") || strings.Contains(errOut, "Warning") {
		t.Fatalf("allowed: out = %q, stderr = %q", out, errOut)
	}
}
