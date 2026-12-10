package app

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/clock"
	"github.com/enbu-net/enbu/pkg/config"
)

func TestCanceledEnvironmentDeleteKeepsConfig(t *testing.T) {
	t.Parallel()
	a := newAlice(t)
	if err := a.CreateEnvironment(bg, "staging"); err != nil {
		t.Fatal(err)
	}
	if err := a.SwitchEnvironment(bg, "default"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := a.DeleteEnvironment(ctx, "staging", false); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled delete: %v", err)
	}
	envs, err := a.ListEnvironments(bg)
	if err != nil || !slices.ContainsFunc(envs, func(e EnvInfo) bool { return e.Name == "staging" }) {
		t.Fatalf("canceled delete removed staging: %v", err)
	}
}

func TestConcurrentEnvironmentCreationPreservesBothChanges(t *testing.T) {
	t.Parallel()
	a := newAlice(t)
	b := *a
	started, resume := make(chan struct{}), make(chan struct{})
	var pause sync.Once
	a.Runtime.NewID = func() string {
		pause.Do(func() {
			close(started)
			<-resume
		})
		return uuid.NewV4().String()
	}
	release := sync.OnceFunc(func() { close(resume) })
	first := make(chan error, 1)
	firstDone := make(chan struct{})
	go func() {
		defer close(firstDone)
		first <- a.CreateEnvironment(bg, "staging")
	}()
	defer func() {
		release()
		<-firstDone
	}()
	select {
	case <-started:
	case err := <-first:
		t.Fatalf("first create failed before allocating an incarnation: %v", err)
	}
	// The first call has read the environments and not written yet.
	second := make(chan error, 1)
	go func() { second <- b.CreateEnvironment(bg, "production") }()
	release()
	for _, result := range []chan error{first, second} {
		if err := <-result; err != nil {
			t.Fatal(err)
		}
	}
	envs, err := a.ListEnvironments(bg)
	if err != nil {
		t.Fatal(err)
	}
	if len(envs) != 3 {
		t.Fatalf("lost a successful update: %+v", envs)
	}
}

func TestPersonalSwitchDoesNotOpenProjectLock(t *testing.T) {
	t.Parallel()
	a := newAlice(t)
	if err := a.CreateEnvironment(bg, "staging"); err != nil {
		t.Fatal(err)
	}
	lock, err := a.lockProject(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Close() }()
	if err := a.SwitchEnvironment(bg, "default"); err != nil {
		t.Fatal(err)
	}
	current, err := a.CurrentEnvironment(bg)
	if err != nil || current != "default" {
		t.Fatalf("personal selection = %q, %v", current, err)
	}
}

func TestProjectLockUsesSameFileForSymlinkedCheckout(t *testing.T) {
	t.Parallel()
	a := newAlice(t)
	alias := filepath.Join(t.TempDir(), "checkout")
	if err := os.Symlink(a.RepositoryDir, alias); err != nil {
		t.Skipf("directory symlinks unavailable: %v", err)
	}
	aliasApp := *a
	aliasApp.RepositoryDir = alias
	first, err := aliasApp.lockProject(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = first.Close() }()
	requireProjectLockBusy(t, a)
}

func TestProjectLockSurvivesGitCleanAndRetries(t *testing.T) {
	t.Parallel()
	git := lookTool(t, "git")
	dir := t.TempDir()
	if out, err := exec.CommandContext(t.Context(), git, "-C", dir, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %s: %v", out, err)
	}
	fake := clock.NewFake()
	a := &App{DataDir: t.TempDir(), RepositoryDir: dir, Runtime: Runtime{Clock: fake}}
	lock, err := a.lockProject(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Close() }()
	if out, err := exec.CommandContext(t.Context(), git, "-C", dir, "clean", "-fd").CombinedOutput(); err != nil && runtime.GOOS != "windows" {
		t.Fatalf("git clean: %s: %v", out, err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	result := make(chan error, 1)
	go func() {
		next, err := a.lockProject(ctx)
		if next != nil {
			_ = next.Close()
		}
		result <- err
	}()
	if err := fake.BlockUntilContext(ctx, 1); err != nil {
		t.Fatalf("second lock did not wait after git clean: %v", err)
	}
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	// A process another test forks at this moment holds the lock's file until
	// it execs, so one retry may still find it busy: keep advancing while the
	// second lock waits again.
	for {
		fake.Advance(time.Second)
		waiting := make(chan error, 1)
		go func() { waiting <- fake.BlockUntilContext(ctx, 1) }()
		select {
		case err := <-result:
			if err != nil {
				t.Fatalf("second lock did not retry successfully: %v", err)
			}
			return
		case err := <-waiting:
			if err != nil {
				t.Fatalf("second lock did not retry successfully: %v", err)
			}
		}
	}
}

func TestProjectLockDoesNotDependOnGitMetadata(t *testing.T) {
	t.Parallel()
	first := t.TempDir()
	second := t.TempDir()
	metadata := t.TempDir()
	if err := os.WriteFile(filepath.Join(metadata, "HEAD"), []byte("ref: refs/heads/main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{first, second} {
		if err := os.WriteFile(filepath.Join(dir, ".git"), []byte("gitdir: "+metadata+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	lock, err := (&App{DataDir: t.TempDir(), RepositoryDir: first}).lockProject(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Close() }()
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	alsoLocked, err := (&App{DataDir: t.TempDir(), RepositoryDir: second}).lockProject(ctx)
	if err != nil {
		t.Fatalf("another checkout could not lock independently: %v", err)
	}
	_ = alsoLocked.Close()

	// The same checkout must still contend when the external metadata is hidden.
	if err := os.Remove(filepath.Join(first, ".git")); err != nil {
		t.Fatal(err)
	}
	requireProjectLockBusy(t, &App{DataDir: t.TempDir(), RepositoryDir: first})
}

func requireProjectLockBusy(t *testing.T, a *App) {
	t.Helper()
	clone := *a
	fake := clock.NewFake()
	clone.Runtime = Runtime{Clock: fake}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	result := make(chan error, 1)
	go func() {
		lock, err := clone.lockProject(ctx)
		if lock != nil {
			_ = lock.Close()
		}
		result <- err
	}()
	if err := fake.BlockUntilContext(ctx, 1); err != nil {
		t.Fatalf("another caller did not wait for the project lock: %v", err)
	}
	cancel()
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatalf("project lock wait: %v", err)
	}
}

func TestProjectLockLeavesExistingIgnoreRulesAlone(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	lockDir := filepath.Join(dir, config.ProjectLockDir)
	if err := os.Mkdir(lockDir, 0o700); err != nil {
		t.Fatal(err)
	}
	ignore := filepath.Join(lockDir, ".gitignore")
	const original = "local.env\n"
	if err := os.WriteFile(ignore, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	a := &App{DataDir: t.TempDir(), RepositoryDir: dir}
	if err := lockOnce(a); !apperr.Is(err, apperr.CodeInvalidArgument) {
		t.Fatalf("unexpected lock directory: %v", err)
	}
	got, err := os.ReadFile(ignore)
	if err != nil || string(got) != original {
		t.Fatalf("ignore rules changed: %q, %v", got, err)
	}
}

func TestProjectLockRejectsSymlinks(t *testing.T) {
	t.Parallel()
	for _, name := range []string{".gitignore", "project.lock"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			lockDir := filepath.Join(dir, config.ProjectLockDir)
			if err := os.Mkdir(lockDir, 0o700); err != nil {
				t.Fatal(err)
			}
			if name != ".gitignore" {
				if err := os.WriteFile(filepath.Join(lockDir, ".gitignore"), []byte("*\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			outside := filepath.Join(t.TempDir(), "outside")
			if err := os.Symlink(outside, filepath.Join(lockDir, name)); err != nil {
				t.Skipf("symlinks unavailable: %v", err)
			}
			a := &App{DataDir: t.TempDir(), RepositoryDir: dir}
			if err := lockOnce(a); !apperr.Is(err, apperr.CodeInvalidArgument) {
				t.Fatalf("lock symlink: %v", err)
			}
			if _, err := os.Stat(outside); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("unexpected file outside the checkout: %v", err)
			}
		})
	}
}

func TestProjectLockPreservesUnreadableIgnoreError(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("requires Unix permission enforcement")
	}
	a := newAlice(t)
	ignore := filepath.Join(a.RepositoryDir, config.ProjectLockDir, ".gitignore")
	if err := os.Chmod(ignore, 0); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(ignore, 0o644) }()
	if err := lockOnce(a); !errors.Is(err, os.ErrPermission) || !apperr.Is(err, apperr.CodeInternal) {
		t.Fatalf("unreadable lock exclusion: %v", err)
	}
}

// lockOnce takes and releases the checkout lock, as an operation that edits
// enbu.toml does.
func lockOnce(a *App) (err error) {
	defer apperr.NormalizeInto(&err)
	lock, err := a.lockProject(bg)
	if err != nil {
		return err
	}
	return lock.Close()
}
