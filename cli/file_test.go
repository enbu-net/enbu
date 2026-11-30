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

func TestAddFilePullAndDeleteFile(t *testing.T) {
	a, _ := newSeededApp(t, nil)
	a.Runtime = &app.Runtime{LocalStateDir: t.TempDir()}
	dir := a.RepositoryDir
	src := filepath.Join(dir, "certs", "server.pem")
	if err := os.MkdirAll(filepath.Dir(src), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src, []byte("cert"), 0o644); err != nil {
		t.Fatal(err)
	}

	cmd := NewWithApp("test", a)
	cmd.SetArgs([]string{"add", "--file", src})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("add --file: %v", err)
	}
	files, err := a.ListFiles(context.Background(), "default")
	if err != nil || len(files) != 1 || files[0].Path != "certs/server.pem" {
		t.Fatalf("files = %v, %v", files, err)
	}

	// --as places it elsewhere; a file outside the folder needs --as.
	outside := filepath.Join(t.TempDir(), "key.pem")
	if err := os.WriteFile(outside, []byte("key"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd = NewWithApp("test", a)
	cmd.SetArgs([]string{"add", "--file", outside})
	if err := cmd.Execute(); !apperr.Is(err, apperr.CodeInvalidArgument) {
		t.Fatalf("outside without --as = %v", err)
	}
	cmd = NewWithApp("test", a)
	cmd.SetArgs([]string{"add", "--file", outside, "--as", "keys/key.pem"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}

	// Without a terminal the new path waits for --yes.
	var stderr bytes.Buffer
	cmd = NewWithApp("test", a)
	cmd.SetErr(&stderr)
	cmd.SetArgs([]string{"pull"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stderr.String(), "keys/key.pem") || !strings.Contains(stderr.String(), "pull --yes") {
		t.Fatalf("pull did not report the waiting file:\n%s", stderr.String())
	}
	if _, err := os.Stat(filepath.Join(dir, "keys", "key.pem")); !os.IsNotExist(err) {
		t.Fatalf("written without confirmation: %v", err)
	}
	cmd = NewWithApp("test", a)
	cmd.SetArgs([]string{"pull", "--yes"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(dir, "keys", "key.pem")); err != nil || string(got) != "key" {
		t.Fatalf("pulled = %q, %v", got, err)
	}

	cmd = NewWithApp("test", a)
	cmd.SetArgs([]string{"delete", "--file", "keys/key.pem"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if files, _ := a.ListFiles(context.Background(), "default"); len(files) != 1 {
		t.Fatalf("after delete = %v", files)
	}
}

func TestPullAsksOnATerminalBeforeSavingNewFiles(t *testing.T) {
	a, _ := newSeededApp(t, nil)
	a.Runtime = &app.Runtime{LocalStateDir: t.TempDir()}
	if err := a.AddFile(context.Background(), "default", "config/app.json", []byte("{}")); err != nil {
		t.Fatal(err)
	}
	old := stdioIsTerminal
	stdioIsTerminal = func() bool { return true }
	t.Cleanup(func() { stdioIsTerminal = old })
	for _, answer := range []string{"n\n", "y\n"} {
		var stderr bytes.Buffer
		cmd := NewWithApp("test", a)
		cmd.SetErr(&stderr)
		cmd.SetIn(strings.NewReader(answer))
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
