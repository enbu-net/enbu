package winbridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	enbuage "github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/clock"
	"github.com/enbu-net/enbu/pkg/identity"
)

const serveEnv = "ENBU_WINBRIDGE_TEST_SERVE"

// TestMain lets the test binary play enbu.exe: started with serveEnv, it
// serves the bridge on stdin and stdout, so the exec path is tested too.
func TestMain(m *testing.M) {
	if dir := os.Getenv(serveEnv); dir != "" {
		s := newServer(dir)
		if err := s.Serve(context.Background(), os.Stdin, os.Stdout); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

type memVault struct {
	mu sync.Mutex
	m  map[string][]byte
}

func (v *memVault) Store(service, key string, value []byte) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.m == nil {
		v.m = map[string][]byte{}
	}
	v.m[service+"/"+key] = append([]byte(nil), value...)
	return nil
}

func (v *memVault) Load(service, key string) ([]byte, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	b, ok := v.m[service+"/"+key]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return append([]byte(nil), b...), nil
}

func (v *memVault) Probe(context.Context) error { return nil }

func (v *memVault) Delete(service, key string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if _, ok := v.m[service+"/"+key]; !ok {
		return fs.ErrNotExist
	}
	delete(v.m, service+"/"+key)
	return nil
}

func newServer(dir string) *Server {
	return &Server{
		Version:    "v1.2.3",
		Identities: &identity.Manager{Dir: dir, Mode: "keyring", Vault: &memVault{}},
	}
}

// pipeClient connects a client to s in this process.
func pipeClient(t *testing.T, s *Server) *Client {
	t.Helper()
	c := &Client{Dial: func(context.Context) (*Conn, error) {
		reqR, reqW := io.Pipe()
		respR, respW := io.Pipe()
		done := make(chan error, 1)
		go func() {
			err := s.Serve(context.Background(), reqR, respW)
			_ = respW.Close()
			done <- err
		}()
		return &Conn{R: respR, W: reqW, Close: func() error {
			_ = reqW.Close()
			return <-done
		}}, nil
	}}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

type observedDoneContext struct {
	context.Context
	observed chan struct{}
	once     sync.Once
}

func (c *observedDoneContext) Done() <-chan struct{} {
	c.once.Do(func() { close(c.observed) })
	return c.Context.Done()
}

func TestCheckProtocolCancelsHandshakeAndReconnects(t *testing.T) {
	t.Parallel()
	c := pipeClient(t, newServer(t.TempDir()))
	dial := c.Dial
	reqR, reqW := io.Pipe()
	respR, respW := io.Pipe()
	t.Cleanup(func() {
		_ = reqR.Close()
		_ = respW.Close()
		_ = reqW.Close()
		_ = respR.Close()
	})
	dials := 0
	c.Dial = func(context.Context) (*Conn, error) {
		dials++
		if dials > 1 {
			return dial(context.Background())
		}
		return &Conn{R: respR, W: reqW, Close: func() error {
			_ = reqW.Close()
			return respR.Close()
		}}, nil
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- c.CheckProtocol(ctx) }()

	// Read the client's request but leave stdout open without a response.
	var req request
	if err := json.NewDecoder(reqR).Decode(&req); err != nil || req.Method != methodHello {
		t.Fatalf("reading hello: got %q, %v", req.Method, err)
	}
	waiting, cancelWaiting := context.WithCancel(t.Context())
	defer cancelWaiting()
	observed := &observedDoneContext{Context: waiting, observed: make(chan struct{})}
	waitingResult := make(chan error, 1)
	go func() { waitingResult <- c.CheckProtocol(observed) }()
	// The stalled hello owns the lock. Done is consulted by the second
	// caller while attempting to acquire it, with its context still live.
	select {
	case <-observed.observed:
	case err := <-waitingResult:
		t.Fatalf("queued preflight returned before cancellation: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("queued preflight did not start waiting")
	}
	cancelWaiting()
	select {
	case err := <-waitingResult:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("queued preflight = %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("queued preflight did not cancel")
	}

	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("stalled preflight = %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("stalled preflight did not cancel")
	}

	retry, stopRetry := context.WithTimeout(t.Context(), 5*time.Second)
	defer stopRetry()
	for range 2 {
		if err := c.CheckProtocol(retry); err != nil {
			t.Fatal(err)
		}
	}
	if dials != 2 {
		t.Fatalf("dialed %d times, want one cancelled and one reused connection", dials)
	}
}

func TestStalledDoctorCanBeCancelledAndClosed(t *testing.T) {
	t.Parallel()
	for _, shutdown := range []string{"context", "close", "timeout"} {
		t.Run(shutdown, func(t *testing.T) {
			t.Parallel()

			reqR, reqW := io.Pipe()
			respR, respW := io.Pipe()
			t.Cleanup(func() {
				_ = reqR.Close()
				_ = respW.Close()
			})
			fakeClock := clock.NewFake()
			c := &Client{Clock: fakeClock, Dial: func(context.Context) (*Conn, error) {
				return &Conn{R: respR, W: reqW}, nil
			}}
			requested := make(chan error, 1)
			go func() {
				dec := json.NewDecoder(reqR)
				var req request
				if err := dec.Decode(&req); err != nil {
					requested <- err
					return
				}
				result, err := json.Marshal(helloResult{Protocol: Protocol, Version: "test"})
				if err == nil {
					err = json.NewEncoder(respW).Encode(response{ID: req.ID, Result: result})
				}
				if err == nil {
					err = dec.Decode(&req)
				}
				if err == nil && req.Method != methodDoctor {
					err = fmt.Errorf("unexpected method %q", req.Method)
				}
				requested <- err
			}()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := make(chan identity.Diagnosis, 1)
			go func() { done <- c.Doctor(ctx) }()
			select {
			case err := <-requested:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("doctor did not send a request")
			}
			closed := make(chan struct{})
			want := context.Canceled
			if shutdown == "close" {
				go func() { _ = c.Close(); close(closed) }()
			} else {
				if shutdown == "timeout" {
					want = context.DeadlineExceeded
					fakeClock.Advance(rpcTimeout)
				} else {
					cancel()
				}
				close(closed)
			}
			select {
			case diagnosis := <-done:
				if diagnosis.WSL == nil || !strings.Contains(diagnosis.WSL.Error, want.Error()) {
					t.Fatalf("diagnosis = %+v", diagnosis)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("doctor stayed blocked")
			}
			select {
			case <-closed:
			case <-time.After(5 * time.Second):
				t.Fatal("Close stayed blocked")
			}
		})
	}
}

func TestCheckProtocolClassifiesHandshakeTimeout(t *testing.T) {
	t.Parallel()
	reqR, reqW := io.Pipe()
	respR, respW := io.Pipe()
	t.Cleanup(func() {
		_ = reqR.Close()
		_ = respW.Close()
	})
	fakeClock := clock.NewFake()
	c := &Client{Clock: fakeClock, Dial: func(context.Context) (*Conn, error) {
		return &Conn{R: respR, W: reqW}, nil
	}}
	t.Cleanup(func() { _ = c.Close() })
	done := make(chan error, 1)
	go func() { done <- c.CheckProtocol(t.Context()) }()
	requested := make(chan error, 1)
	go func() {
		var req request
		requested <- json.NewDecoder(reqR).Decode(&req)
	}()
	select {
	case err := <-requested:
		if err != nil {
			t.Fatal(err)
		}
	case err := <-done:
		t.Fatalf("handshake returned before sending a request: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("handshake did not send a request")
	}
	fakeClock.Advance(rpcTimeout)
	select {
	case err := <-done:
		var unavailable *identity.UnavailableError
		if !errors.As(err, &unavailable) || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("handshake timeout = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("handshake stayed blocked")
	}
}

func TestBeginRejectsClosingBridge(t *testing.T) {
	t.Parallel()
	c := &Client{closing: true}
	if ctx, done, err := c.begin(t.Context()); err == nil || ctx != nil || done != nil {
		t.Fatal("closing bridge returned a usable operation")
	}
}

func TestRequestDeadlineStartsAfterAcquiringStream(t *testing.T) {
	t.Parallel()
	fake := clock.NewFake()
	c := &Client{Clock: fake}
	if err := c.mu.acquire(t.Context()); err != nil {
		t.Fatal(err)
	}
	parent := &observedDoneContext{Context: t.Context(), observed: make(chan struct{})}
	result := make(chan error, 1)
	go func() {
		ctx, done, err := c.begin(parent)
		if err == nil {
			err = ctx.Err()
			done()
		}
		result <- err
	}()
	select {
	case <-parent.observed:
	case <-time.After(5 * time.Second):
		t.Fatal("request did not queue")
	}
	fake.Advance(2 * rpcTimeout)
	c.mu.Unlock()
	if err := <-result; err != nil {
		t.Fatalf("queued request already expired: %v", err)
	}
}

// After enbu.exe restarts, a handle from the old process may name another key
// in the new one, so it is refused, and closing it sends nothing.
func TestAHandleBelongsToItsProcess(t *testing.T) {
	t.Parallel()
	c := pipeClient(t, newServer(t.TempDir()))
	device, info, _, err := c.Create(context.Background(), "a")
	if err != nil {
		t.Fatal(err)
	}
	old, signer := device.Identity, device.Signer
	if err := c.Close(); err != nil { // the stream ends, as when enbu.exe dies
		t.Fatal(err)
	}
	if _, _, _, err := c.Create(context.Background(), "b"); err != nil {
		t.Fatal(err)
	}
	ct, err := enbuage.EncryptForPublicKeys([]byte("secret"), []string{info.Recipient})
	if err != nil {
		t.Fatal(err)
	}
	var unavailable *identity.UnavailableError
	if _, err := enbuage.Decrypt(ct, old); !errors.As(err, &unavailable) {
		t.Fatalf("decrypt with a handle of the old process = %v, want unavailable", err)
	}
	if _, err := signer.Sign("d", []byte("x")); !errors.As(err, &unavailable) {
		t.Fatalf("sign with a handle of the old process = %v, want unavailable", err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
}
