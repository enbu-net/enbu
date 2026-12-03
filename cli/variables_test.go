package cli

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// set and unset change one key-value file by name, any file; a bare KEY
// reads its value from standard input, and no value is printed.
func TestSetAndUnsetVariables(t *testing.T) {
	a, _ := newSeededApp(t, nil)
	a.DataDir = t.TempDir()
	t.Chdir(a.RepositoryDir)
	out, _, err := run(t, a, "s3cret\n", "set", "config/app.env", "URL=https://example.test", "TOKEN")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "s3cret") || strings.Contains(out, "example.test") || !strings.Contains(out, "TOKEN, URL") {
		t.Fatalf("output = %q", out)
	}
	got, err := a.ListVariables(context.Background(), "default", "config/app.env")
	if err != nil || got["TOKEN"] != "s3cret" || got["URL"] != "https://example.test" {
		t.Fatalf("variables = %v, %v", got, err)
	}
	out, _, err = run(t, a, "", "unset", "config/app.env", "URL", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var report struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &report); err != nil || report.Data["action"] != "unset" || report.Data["file"] != "config/app.env" {
		t.Fatalf("json = %q, %v", out, err)
	}
	if got, _ := a.ListVariables(context.Background(), "default", "config/app.env"); len(got) != 1 {
		t.Fatalf("variables after unset = %v", got)
	}
}

// A bare KEY with nothing on standard input fails without writing.
func TestSetWithoutValueFails(t *testing.T) {
	a, _ := newSeededApp(t, nil)
	a.DataDir = t.TempDir()
	t.Chdir(a.RepositoryDir)
	if _, _, err := run(t, a, "", "set", "app.env", "TOKEN"); err == nil {
		t.Fatal("set without a value succeeded")
	}
	if got, _ := a.ListVariables(context.Background(), "default", "app.env"); len(got) != 0 {
		t.Fatalf("variables = %v", got)
	}
}

// unset names the variables the file did not have instead of reporting them
// removed, and set says when there is no copy here to update.
func TestUnsetMissingAndSetWithoutCopy(t *testing.T) {
	a, _ := newSeededApp(t, nil)
	a.DataDir = t.TempDir()
	t.Chdir(a.RepositoryDir)
	out, _, err := run(t, a, "", "set", "app.env", "PORT=1")
	if err != nil || !strings.Contains(out, "There is no copy here") {
		t.Fatalf("set = %q, %v", out, err)
	}
	out, _, err = run(t, a, "", "unset", "app.env", "NOPE")
	if err != nil || !strings.Contains(out, "NOPE is not in app.env") || strings.Contains(out, "Removed") {
		t.Fatalf("unset of a missing variable = %q, %v", out, err)
	}
	out, _, err = run(t, a, "", "unset", "app.env", "PORT", "NOPE")
	if err != nil || !strings.Contains(out, "NOPE is not in app.env") || !strings.Contains(out, "✓ Removed PORT from app.env") {
		t.Fatalf("unset = %q, %v", out, err)
	}
	// PORT was the file's last variable: there is nothing left to pull.
	if !strings.Contains(out, "no longer has this file") || strings.Contains(out, "enbu pull") {
		t.Fatalf("unset of the last variable = %q", out)
	}
}
