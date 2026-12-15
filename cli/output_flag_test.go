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
			if tt.json {
				result := assertOneJSONObject(t, stdout.String())
				if result["ok"] != false || stderr.Len() != 0 {
					t.Fatalf("stdout = %q, stderr = %q; want a single JSON failure", stdout.String(), stderr.String())
				}
			} else if stdout.Len() != 0 || !strings.HasPrefix(stderr.String(), "Error: ") {
				t.Fatalf("stdout = %q, stderr = %q; want an error on stderr only", stdout.String(), stderr.String())
			}
		})
	}
}
