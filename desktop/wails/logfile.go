package main

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/enbu-net/enbu/pkg/clock"
)

// logMaxAge is how long a log file stays after its last write. Every start
// writes a new file, and the OS's log folders are not cleaned up on their own.
// Age, not a count, decides, so a start never removes the log another running
// app (another data directory, or a second launch) still writes to.
const logMaxAge = 30 * 24 * time.Hour

// logPrefix and logSuffix frame the names of the app's log files.
const (
	logPrefix = "enbu-"
	logSuffix = ".log"
)

// setupLogger opens a new log file in dir (config.LogDir) and sends the
// default logger there, after removing the logs nothing wrote to for
// logMaxAge. Without the folder the app logs to stderr only; it never logs to a
// shared temporary directory.
func setupLogger(dir string) *os.File {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		slog.Warn("no log file: the log directory cannot be created", logKeyError, err)
		return nil
	}
	now := clock.New().Now()
	pruneLogs(dir, now.Add(-logMaxAge))
	name := filepath.Join(dir, fmt.Sprintf("%s%s-%d%s", logPrefix, now.Format("20060102-150405"), os.Getpid(), logSuffix))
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

// pruneLogs removes the app's log files in dir last written before cutoff.
// A file that cannot be removed stays; the next start tries again.
func pruneLogs(dir string, cutoff time.Time) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		name := e.Name()
		if !e.Type().IsRegular() || !strings.HasPrefix(name, logPrefix) || !strings.HasSuffix(name, logSuffix) {
			continue
		}
		if info, err := e.Info(); err == nil && info.ModTime().Before(cutoff) {
			_ = os.Remove(filepath.Join(dir, name))
		}
	}
}
