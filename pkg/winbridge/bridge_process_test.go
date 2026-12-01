package winbridge

import (
	"context"
	"errors"
	"io"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/enbu-net/enbu/pkg/identity"
	"github.com/jonboulle/clockwork"
)

func TestCloseKillsAStuckExe(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("uses sleep")
	}
	cmd := exec.Command("sleep", "60")
	if err := cmd.Start(); err != nil {
		t.Skip("no sleep: ", err)
	}
	fake := clockwork.NewFakeClock()
	done := make(chan error, 1)
	go func() { done <- waitOrKill(cmd, fake, closeGrace) }()
	if err := fake.BlockUntilContext(context.Background(), 1); err != nil {
		t.Fatal(err)
	}
	fake.Advance(closeGrace)
	if err := <-done; err == nil {
		t.Fatal("a stuck process exited cleanly")
	}
}

func TestAnExeThatCannotStartNamesInterop(t *testing.T) {
	t.Parallel()
	missing := filepath.Join(t.TempDir(), "enbu.exe")
	c := &Client{Dial: func(context.Context) (*Conn, error) { return Exec(missing) }}
	_, err := c.Info("ws")
	if !errors.Is(err, identity.ErrUnavailable) || !strings.Contains(err.Error(), "interop") || !strings.Contains(err.Error(), missing) {
		t.Fatalf("Info = %v, want unavailable naming the path and interop", err)
	}
}

func TestAnOlderExeIsNamed(t *testing.T) {
	t.Parallel()
	// An enbu.exe without the bridge prints its usage error and exits.
	c := &Client{Dial: func(context.Context) (*Conn, error) {
		return &Conn{R: io.NopCloser(strings.NewReader("")), W: nopWriteCloser{io.Discard}, Close: func() error { return nil }}, nil
	}}
	_, err := c.Info("ws")
	if !errors.Is(err, identity.ErrUnavailable) || !strings.Contains(err.Error(), "same version") {
		t.Fatalf("Info = %v, want a version hint", err)
	}
}

type nopWriteCloser struct{ io.Writer }

func (nopWriteCloser) Close() error { return nil }

func TestCloseDoesNotWaitForDial(t *testing.T) {
	t.Parallel()
	started := make(chan context.Context, 1)
	release := make(chan struct{})
	defer close(release)
	client := &Client{Dial: func(ctx context.Context) (*Conn, error) {
		started <- ctx
		<-release
		return nil, ctx.Err()
	}}
	check := make(chan error, 1)
	go func() { check <- client.CheckProtocol(t.Context()) }()
	var dial context.Context
	select {
	case dial = <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("dial did not start")
	}
	closed := make(chan error, 1)
	go func() { closed <- client.Close() }()
	select {
	case err := <-closed:
		if err != nil || !errors.Is(dial.Err(), context.Canceled) {
			t.Fatalf("close = %v; dial context = %v", err, dial.Err())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("close stayed blocked in dial")
	}
	select {
	case err := <-check:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("protocol check = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("check stayed blocked in dial")
	}
}

func TestCanceledDialDiscardsLateConnection(t *testing.T) {
	t.Parallel()
	started, release, discarded := make(chan struct{}), make(chan struct{}), make(chan struct{})
	r, w := io.Pipe()
	defer func() { _ = r.Close(); _ = w.Close() }()
	client := &Client{Dial: func(context.Context) (*Conn, error) {
		close(started)
		<-release
		return &Conn{R: r, W: w, Close: func() error { close(discarded); return nil }}, nil
	}}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- client.CheckProtocol(ctx) }()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("dial did not start")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			close(release)
			t.Fatalf("protocol check = %v", err)
		}
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("check stayed blocked in dial")
	}
	close(release)
	select {
	case <-discarded:
	case <-time.After(5 * time.Second):
		t.Fatal("late connection leaked")
	}
}

func TestCanceledStartupDoesNotOverlapRetries(t *testing.T) {
	t.Parallel()
	attempts := make(chan struct{}, 8)
	release := make(chan struct{})
	client := &Client{Dial: func(ctx context.Context) (*Conn, error) {
		attempts <- struct{}{}
		<-release
		return nil, ctx.Err()
	}}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	first := make(chan error, 1)
	go func() { first <- client.CheckProtocol(ctx) }()
	select {
	case <-attempts:
	case <-time.After(5 * time.Second):
		t.Fatal("startup did not begin")
	}
	cancel()
	if err := <-first; !errors.Is(err, context.Canceled) {
		t.Fatalf("first request: %v", err)
	}
	pending := client.dialing
	for range 3 {
		retry, stop := context.WithTimeout(t.Context(), time.Second)
		err := client.CheckProtocol(retry)
		stop()
		if !errors.Is(err, identity.ErrUnavailable) || errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("retry while startup is blocked: %v", err)
		}
	}
	select {
	case <-attempts:
		t.Fatal("a retry started another worker")
	default:
	}
	close(release)
	select {
	case <-pending:
	case <-time.After(5 * time.Second):
		t.Fatal("startup worker did not exit")
	}
	client.Dial = func(context.Context) (*Conn, error) {
		attempts <- struct{}{}
		return nil, errors.New("test startup failed")
	}
	if err := client.CheckProtocol(t.Context()); !errors.Is(err, identity.ErrUnavailable) {
		t.Fatalf("retry after startup finished: %v", err)
	}
	select {
	case <-attempts:
	default:
		t.Fatal("startup could not be retried")
	}
}

func TestOpenClassifiesStartupDeadline(t *testing.T) {
	t.Parallel()
	fake := clockwork.NewFakeClock()
	started := make(chan struct{})
	client := &Client{Clock: fake, Dial: func(ctx context.Context) (*Conn, error) {
		close(started)
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	done := make(chan error, 1)
	go func() {
		_, err := client.Info("ws")
		done <- err
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("startup did not begin")
	}
	fake.Advance(rpcTimeout)
	select {
	case err := <-done:
		if !errors.Is(err, identity.ErrUnavailable) || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("startup deadline: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("request stayed blocked")
	}
}
