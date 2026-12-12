package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Git can check out workflows with CRLF. Match multiline steps and shell
// continuations against the same text on every platform.
func readWorkflowText(t *testing.T, file string) string {
	t.Helper()
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(string(data), "\r\n", "\n")
}

func TestReadWorkflowTextNormalizesCheckoutLineEndings(t *testing.T) {
	t.Parallel()
	const want = "with:\n  set: desktop\nInvoke-RestMethod `\n  https://ghcr.io/\ncurl \\\n  https://example.org/\n"
	file := filepath.Join(t.TempDir(), "workflow.yaml")
	for _, newline := range []string{"\n", "\r\n"} {
		data := strings.ReplaceAll(want, "\n", newline)
		if err := os.WriteFile(file, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := readWorkflowText(t, file); got != want {
			t.Errorf("line ending %q gave %q, want %q", newline, got, want)
		}
	}
}
