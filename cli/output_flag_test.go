package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/apperr"
)

func TestErrorOutputHonorsLastJSONFlag(t *testing.T) {
	t.Parallel()
	tests := []struct {
		flags []string
		json  bool
	}{
		{flags: []string{"--json", "--json=false"}},
		{flags: []string{"--json=0"}},
		{flags: []string{"--json=False"}},
		{flags: []string{"--json=false", "--json"}, json: true},
		{flags: []string{"--json", "--name", "--json=false"}, json: true},
	}
	for _, tt := range tests {
		t.Run(strings.Join(tt.flags, " "), func(t *testing.T) {
			t.Parallel()
			args := append([]string{"add"}, tt.flags...)
			cmd := NewWithApp("test", &app.App{DataDir: t.TempDir()})
			var stdout, stderr bytes.Buffer
			cmd.SetOut(&stdout)
			cmd.SetErr(&stderr)
			cmd.SetArgs(args)
			err := cmd.Execute()
			if !apperr.Is(err, apperr.CodeUsageInvalid) {
				t.Fatalf("error = %v, want invalid usage", err)
			}
			RenderExecutionError(cmd, err, args, false)
			assertErrorOutput(t, stdout.String(), stderr.String(), tt.json)
		})
	}
}

func TestRunErrorOutputUsesOnlyEnbuFlags(t *testing.T) {
	t.Parallel()
	tests := []struct {
		args []string
		json bool
	}{
		{args: []string{"run", "--json", "child", "--json=false"}, json: true},
		{args: []string{"--json", "run", "child", "--json=false"}, json: true},
		{args: []string{"run", "child", "--json"}},
		{args: []string{"run", "--json=false", "child", "--json"}},
		{args: []string{"run", "--json", "--json=false", "child", "--json"}},
		{args: []string{"run", "--json", "--file", "--json=false", "child"}, json: true},
		{args: []string{"run", "--json", "--", "child", "--json=false"}, json: true},
		{args: []string{"run", "--unknown", "--json", "child", "--json=false"}, json: true},
		{args: []string{"run", "-", "--json"}},
	}
	for _, tt := range tests {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			cmd := New("test", &app.App{DataDir: t.TempDir(), RepositoryDir: dir}, Process{Dir: dir})
			var stdout, stderr bytes.Buffer
			cmd.SetOut(&stdout)
			cmd.SetErr(&stderr)
			cmd.SetArgs(tt.args)
			err := cmd.Execute()
			if err == nil {
				t.Fatal("missing workspace or invalid flags unexpectedly succeeded")
			}
			RenderExecutionError(cmd, err, tt.args, false)
			assertErrorOutput(t, stdout.String(), stderr.String(), tt.json)
		})
	}
}

func assertErrorOutput(t *testing.T, stdout, stderr string, wantJSON bool) {
	t.Helper()
	if wantJSON {
		result := assertOneJSONObject(t, stdout)
		if result["ok"] != false || stderr != "" {
			t.Fatalf("stdout = %q, stderr = %q; want a single JSON failure", stdout, stderr)
		}
	} else if stdout != "" || !strings.HasPrefix(stderr, "Error: ") {
		t.Fatalf("stdout = %q, stderr = %q; want an error on stderr only", stdout, stderr)
	}
}
