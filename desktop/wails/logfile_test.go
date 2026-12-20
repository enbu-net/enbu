package main

import (
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestPruneLogsKeepsTheNewest(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	names := []string{
		"enbu-20261201-090000-11.log",
		"enbu-20261202-090000-12.log",
		"enbu-20261203-090000-13.log",
		"enbu-20261204-090000-14.log",
		"notes.txt",
		"enbu-update.tmp",
	}
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "enbu-dir.log"), 0o700); err != nil {
		t.Fatal(err)
	}

	pruneLogs(dir, 2)

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range entries {
		got = append(got, e.Name())
	}
	want := []string{
		"enbu-20261203-090000-13.log",
		"enbu-20261204-090000-14.log",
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
