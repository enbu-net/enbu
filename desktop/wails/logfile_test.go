package main

import (
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestPruneLogsRemovesOnlyOldLogs(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	cutoff := now.Add(-logMaxAge)
	files := map[string]time.Time{
		// Started long ago but still written to: another running app's log.
		"enbu-20261001-090000-11.log": now.Add(-time.Minute),
		"enbu-20261002-090000-12.log": cutoff.Add(-time.Hour),
		"enbu-20261219-090000-13.log": now.Add(-24 * time.Hour),
		"notes.txt":                   cutoff.Add(-time.Hour),
		"enbu-update.tmp":             cutoff.Add(-time.Hour),
	}
	for name, mtime := range files {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, mtime, mtime); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "enbu-dir.log"), 0o700); err != nil {
		t.Fatal(err)
	}

	pruneLogs(dir, cutoff)

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range entries {
		got = append(got, e.Name())
	}
	want := []string{
		"enbu-20261001-090000-11.log",
		"enbu-20261219-090000-13.log",
		"enbu-dir.log",
		"enbu-update.tmp",
		"notes.txt",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("left %q, want %q", got, want)
	}
}

func TestSetupLoggerCreatesTheFolder(t *testing.T) { //nolint:paralleltest // replaces the default logger
	previous := slog.Default()
	t.Cleanup(func() { slog.SetDefault(previous) })
	dir := filepath.Join(t.TempDir(), "state", "enbu", "logs")
	f := setupLogger(dir)
	if f == nil {
		t.Fatal("setupLogger returned no file")
	}
	t.Cleanup(func() { _ = f.Close() })
	if filepath.Dir(f.Name()) != dir {
		t.Fatalf("log file %q is not in %q", f.Name(), dir)
	}
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !info.IsDir() {
		t.Fatalf("%q is not a directory", dir)
	}
}
