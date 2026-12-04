package main

import (
	"os"
	"os/exec"
	"testing"
)

// lookTool finds name on PATH. Without it the test skips on a developer's
// machine but fails in CI, whose runners must not lose the check silently.
func lookTool(t *testing.T, name string) string {
	t.Helper()
	path, err := exec.LookPath(name)
	if err == nil {
		return path
	}
	if os.Getenv("CI") != "" {
		t.Fatalf("%s is not installed on this CI runner: %v", name, err)
	}
	t.Skipf("%s is not installed", name)
	return ""
}
