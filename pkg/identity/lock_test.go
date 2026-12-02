package identity

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/enbu-net/enbu/pkg/clock"
	"github.com/enbu-net/enbu/pkg/fsutil"
)

func TestCreationLockProcess(t *testing.T) {
	t.Parallel()
	path := os.Getenv("ENBU_TEST_CREATION_LOCK")
	if path == "" {
		return
	}
	f, err := acquireCreationLock(context.Background(), clock.New(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	fmt.Println("locked")
	// The parent kills this process while it owns the lock.
	time.Sleep(time.Minute)
}

func TestCreationLockReleasedAfterProcessDeath(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "identity.lockfile")
	cmd := exec.Command(os.Args[0], "-test.run=^TestCreationLockProcess$")
	cmd.Env = append(os.Environ(), "ENBU_TEST_CREATION_LOCK="+path)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	ready := make(chan string, 1)
	go func() {
		scanner := bufio.NewScanner(stdout)
		if scanner.Scan() {
			ready <- scanner.Text()
		} else {
			ready <- "process exited before acquiring lock"
		}
	}()
	select {
	case line := <-ready:
		if line != "locked" {
			t.Fatal(line)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for lock holder")
	}
	if f, err := fsutil.LockFile(path, false); err == nil {
		_ = f.Close()
		t.Fatal("acquired another process's lock")
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	f, err := acquireCreationLock(context.Background(), clock.New(), path)
	if err != nil {
		t.Fatalf("lock survived process death: %v", err)
	}
	_ = f.Close()
	// Reopening the retained file must also work after a normal close.
	f, err = acquireCreationLock(context.Background(), clock.New(), path)
	if err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
}

// A cancelled caller stops waiting for the creation lock and for the keys.
func TestCancelledContextStopsIdentityCalls(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "identity.lockfile")
	held, err := fsutil.LockFile(path, false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = held.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if f, err := acquireCreationLock(ctx, clock.New(), path); !errors.Is(err, context.DeadlineExceeded) {
		if f != nil {
			_ = f.Close()
		}
		t.Fatalf("lock wait error = %v, want the deadline", err)
	}
	cancelled, stop := context.WithCancel(context.Background())
	stop()
	m := &Manager{Dir: dir, Mode: ModeKeyring}
	if _, err := m.Load(cancelled, "workspace"); !errors.Is(err, context.Canceled) {
		t.Fatalf("Load error = %v, want cancelled", err)
	}
	if _, _, _, err := m.Create(cancelled, "workspace"); !errors.Is(err, context.Canceled) {
		t.Fatalf("Create error = %v, want cancelled", err)
	}
}
