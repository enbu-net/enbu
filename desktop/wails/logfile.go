package main

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/enbu-net/enbu/pkg/clock"
)

// keptLogs is how many log files stay after a start, the new one included.
// Every start writes a new file, and the OS's log folders are not cleaned up
// on their own.
const keptLogs = 20

// logPrefix and logSuffix frame the names of the app's log files.
const (
	logPrefix = "enbu-"
	logSuffix = ".log"
)

// setupLogger opens a new log file in dir (config.LogDir) and sends the
// default logger there, after removing all but the newest keptLogs-1
// earlier files. Without the folder the app logs to stderr only; it never logs to a
// shared temporary directory.
func setupLogger(dir string) *os.File {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		slog.Warn("no log file: the log directory cannot be created", logKeyError, err)
		return nil
	}
	pruneLogs(dir, keptLogs-1)
	name := filepath.Join(dir, fmt.Sprintf("%s%s-%d%s", logPrefix, clock.New().Now().Format("20060102-150405"), os.Getpid(), logSuffix))
	f, err := os.OpenFile(name, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		slog.Warn("no log file", logKeyError, err)
		return nil
	}
	h := slog.NewTextHandler(f, &slog.HandlerOptions{
		Level:     slog.LevelDebug,
		AddSource: true,
	})
	slog.SetDefault(slog.New(h))
	slog.Info("enbu desktop starting", "log", name)
	return f
}

// pruneLogs removes the app's log files in dir except the newest keep. The
// names start with the time of the run, so the newest sort last. A file
// another running app still writes may stay on Windows; the next start tries
// again.
func pruneLogs(dir string, keep int) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	var logs []string
	for _, e := range entries {
		if name := e.Name(); e.Type().IsRegular() && strings.HasPrefix(name, logPrefix) && strings.HasSuffix(name, logSuffix) {
			logs = append(logs, name)
		}
	}
	if len(logs) <= keep {
		return
	}
	slices.Sort(logs)
	for _, name := range logs[:len(logs)-keep] {
		_ = os.Remove(filepath.Join(dir, name))
	}
}
