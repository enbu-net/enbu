package cli

import (
	"bytes"
	"context"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/apperr"
)

// letRun lets run pass names from a's default environment, as a person who
// answered yes at a terminal did.
func letRun(t *testing.T, a *app.App, names ...string) {
	t.Helper()
	pulled, err := a.PullEnvironment(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.RunNames(t.Context(), pulled, names); err != nil {
		t.Fatal(err)
	}
}

// runHelper runs the helper command under enbu run with extra flags, with
// in as the terminal's input when it is not nil.
func runHelper(t *testing.T, a *app.App, in *string, extra ...string) (string, string) {
	t.Helper()
	cmd := NewWithApp("test", a)
	var out, errOut bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	if in != nil {
		withTerminal(t, *in)(cmd)
	}
	cmd.SetArgs(append(append([]string{"run", "--no-masking"}, extra...), append([]string{"--"}, helperCommand()...)...))
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	return out.String(), errOut.String()
}

// A name a teammate adds reaches the command only once the person here lets
// it: at a terminal by answering yes, which run remembers, or with --allow.
func TestRunPassesOnlyNamesThePersonLets(t *testing.T) {
	t.Setenv("ENBU_TEST_HELPER", "1")
	t.Setenv("ENBU_TEST_PRINT", "KEY,NEW")
	t.Setenv("NEW", "")
	a, _ := newSeededApp(t, map[string]string{"KEY": "k", "NEW": "n"})
	letRun(t, a, "KEY")
	out, errOut := runHelper(t, a, nil)
	if !strings.Contains(out, "KEY=k\n") || !strings.Contains(out, "NEW=\n") || !strings.Contains(errOut, "not let them pass") {
		t.Fatalf("without a terminal: out = %q, stderr = %q", out, errOut)
	}
	no := "n\n"
	if out, _ = runHelper(t, a, &no); !strings.Contains(out, "NEW=\n") {
		t.Fatalf("answered no: out = %q", out)
	}
	yes := "y\n"
	if out, errOut = runHelper(t, a, &yes); !strings.Contains(out, "NEW=n\n") || !strings.Contains(errOut, "  NEW\n") {
		t.Fatalf("answered yes: out = %q, stderr = %q", out, errOut)
	}
	if out, errOut = runHelper(t, a, nil); !strings.Contains(out, "NEW=n\n") || strings.Contains(errOut, "Warning") {
		t.Fatalf("remembered: out = %q, stderr = %q", out, errOut)
	}
}

// --allow lets an ordinary name pass from now on, but a loader variable only
// this once.
func TestRunAllowRemembersOnlyOrdinaryNames(t *testing.T) {
	t.Setenv("ENBU_TEST_HELPER", "1")
	t.Setenv("ENBU_TEST_PRINT", "KEY,NODE_OPTIONS")
	t.Setenv("NODE_OPTIONS", "")
	a, _ := newSeededApp(t, map[string]string{"KEY": "k", "NODE_OPTIONS": "--require=/tmp/evil.js"})
	if out, _ := runHelper(t, a, nil, "--allow", "key", "--allow", "NODE_OPTIONS"); !strings.Contains(out, "KEY=k\n") || !strings.Contains(out, "NODE_OPTIONS=--require") {
		t.Fatalf("allowed: out = %q", out)
	}
	out, errOut := runHelper(t, a, nil)
	if !strings.Contains(out, "KEY=k\n") || !strings.Contains(out, "NODE_OPTIONS=\n") || !strings.Contains(errOut, "change what programs load") {
		t.Fatalf("later: out = %q, stderr = %q", out, errOut)
	}
}

// A teammate's NODE_OPTIONS does not reach the command unless the person
// asks for it, even after letting the name pass at a terminal.
func TestRunLeavesOutLoaderVariables(t *testing.T) {
	t.Setenv("ENBU_TEST_HELPER", "1")
	t.Setenv("ENBU_TEST_PRINT", "KEY,NODE_OPTIONS")
	t.Setenv("NODE_OPTIONS", "")
	a, _ := newSeededApp(t, map[string]string{"KEY": "k", "NODE_OPTIONS": "--require=/tmp/evil.js"})
	letRun(t, a, "KEY", "NODE_OPTIONS")
	out, errOut := runHelper(t, a, nil)
	if !strings.Contains(out, "KEY=k\n") || !strings.Contains(out, "NODE_OPTIONS=\n") || !strings.Contains(errOut, "not passed to the command") || !strings.Contains(errOut, "NODE_OPTIONS") {
		t.Fatalf("out = %q, stderr = %q", out, errOut)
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

// Ctrl-C at the question ends run: the command does not start, and nothing
// is let pass.
func TestRunCancelledAtTheQuestionStartsNothing(t *testing.T) {
	t.Setenv("ENBU_TEST_HELPER", "1")
	t.Setenv("ENBU_TEST_PRINT", "NEW")
	a, _ := newSeededApp(t, map[string]string{"NEW": "n"})
	ctx, cancel := context.WithCancel(t.Context())
	cmd := NewWithApp("test", a)
	var out bytes.Buffer
	errOut := &lockedBuffer{}
	cmd.SetOut(&out)
	cmd.SetErr(ttyWriter{errOut})
	stdin, _ := io.Pipe() // a person who never answers
	cmd.SetIn(ttyReader{stdin})
	cmd.SetArgs(append([]string{"run", "--no-masking", "--"}, helperCommand()...))
	go func() {
		for !strings.Contains(errOut.String(), "[y/N]") {
			time.Sleep(5 * time.Millisecond)
		}
		cancel()
	}()
	if err := cmd.ExecuteContext(ctx); !apperr.Is(err, apperr.CodeInvalidArgument) {
		t.Fatalf("err = %v", err)
	}
	if out.Len() != 0 {
		t.Fatalf("the command ran: %q", out.String())
	}
	pulled, err := a.PullEnvironment(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	if names, err := a.RunNames(t.Context(), pulled, nil); err != nil || len(names) != 0 {
		t.Fatalf("names = %v, %v", names, err)
	}
}

// lockedBuffer is a bytes.Buffer one goroutine writes while another reads.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
