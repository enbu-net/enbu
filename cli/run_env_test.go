package cli

import (
	"bytes"
	"io"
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
func TestRunLeavesOutLoaderVariables(t *testing.T) {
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

// The prefixes and exact names catch their families and nothing that only
// starts alike.
func TestIsLoaderVariable(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]bool{
		"LD_PRELOAD": true, "ld_library_path": true, "PIP_INDEX_URL": true, "PYTHONWARNINGS": true,
		"CARGO_BUILD_RUSTC_WRAPPER": true, "BUNDLE_GEMFILE": true, "RUBYGEMS_HOST": true,
		"SSH_ASKPASS": true, "GOFLAGS": true, "Https_Proxy": true, "NODE_EXTRA_CA_CERTS": true, "HOME": true,
		"PIPELINE_ID": false, "LDAP_URL": false, "PATHS": false, "HOMEPAGE_URL": false, "CARGO": false,
		"BUNDLER": false, "SHELLY": false, "API_KEY": false, "CCACHE": false,
	} {
		if got := isLoaderVariable(name); got != want {
			t.Errorf("isLoaderVariable(%q) = %v, want %v", name, got, want)
		}
	}
}

// A value run leaves out is still concealed: the command can hold the same
// value from the shell, such as a proxy URL with a password.
func TestRunMasksLeftOutValues(t *testing.T) {
	proxy := "http://user:hunter2@proxy.example:3128"
	t.Setenv("ENBU_TEST_HELPER", "1")
	t.Setenv("ENBU_TEST_PRINT", "HTTPS_PROXY,HTTP_PROXY")
	t.Setenv("HTTPS_PROXY", proxy)
	t.Setenv("HTTP_PROXY", proxy) // the same value under another name
	a, _ := newSeededApp(t, map[string]string{"HTTPS_PROXY": proxy})
	cmd := NewWithApp("test", a)
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(io.Discard)
	cmd.SetArgs(append([]string{"run", "--"}, helperCommand()...))
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "hunter2") {
		t.Fatalf("output = %q", out.String())
	}
}

// A value run leaves out that the command does not have reads as it is.
func TestRunShowsLeftOutValuesTheCommandLacks(t *testing.T) {
	proxy := "http://team-proxy.example:3128"
	t.Setenv("ENBU_TEST_HELPER", "1")
	t.Setenv("ENBU_TEST_PRINT", "SHOWN")
	t.Setenv("HTTPS_PROXY", "http://other-proxy.example:8080")
	t.Setenv("SHOWN", "via "+proxy)
	a, _ := newSeededApp(t, map[string]string{"HTTPS_PROXY": proxy})
	cmd := NewWithApp("test", a)
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(io.Discard)
	cmd.SetArgs(append([]string{"run", "--"}, helperCommand()...))
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "SHOWN=via "+proxy+"\n") {
		t.Fatalf("output = %q", out.String())
	}
}
