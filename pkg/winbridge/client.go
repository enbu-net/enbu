package winbridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sync"
	"time"

	"github.com/enbu-net/enbu/pkg/clock"
)

// Conn is one bridge stream: requests go to W, responses come from R. Close
// ends the Windows process.
type Conn struct {
	R     io.ReadCloser
	W     io.WriteCloser
	Close func() error
	abort func()
}

// Client is the WSL side. It implements the app's identity store by asking
// the Windows enbu.exe, which it starts on first use and keeps for the life
// of this process.
type Client struct {
	// Dial opens the stream and may stop opening it when ctx ends.
	// Nil starts enbu.exe from Locate.
	Dial func(context.Context) (*Conn, error)
	// Clock supplies the RPC deadline. Nil uses the system clock.
	Clock clock.Clock

	mu      contextMutex
	conn    *Conn
	enc     *json.Encoder
	dec     *json.Decoder
	next    uint64
	gen     uint64 // counts connections; a handle is valid only on its own
	exe     string
	version string
	dialing <-chan struct{} // guarded by mu, closed after the startup worker exits

	closeMu  sync.Mutex
	activeMu sync.Mutex
	cancel   context.CancelFunc
	closing  bool
}

// contextMutex lets a cancelled preflight leave the queue even if an
// earlier RPC is still waiting for Windows.
type contextMutex struct {
	once sync.Once
	slot chan struct{}
}

func (m *contextMutex) acquire(ctx context.Context) error {
	m.once.Do(func() { m.slot = make(chan struct{}, 1) })
	select {
	case m.slot <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (m *contextMutex) Unlock() { <-m.slot }

const rpcTimeout = time.Minute

// begin registers cancellation independently of the stream lock so Close can
// interrupt a request even while it is blocked in pipe I/O.
func (c *Client) begin(parent context.Context) (context.Context, func(), error) {
	if err := c.mu.acquire(parent); err != nil {
		return nil, nil, err
	}
	c.activeMu.Lock()
	err := parent.Err()
	if c.closing && err == nil {
		err = unavailable(errors.New("the Windows bridge is closing"))
	}
	if err != nil {
		c.activeMu.Unlock()
		c.mu.Unlock()
		return nil, nil, err
	}
	cclock := c.Clock
	if cclock == nil {
		cclock = clock.New()
	}
	ctx, cancel := clock.WithTimeout(parent, cclock, rpcTimeout)
	c.cancel = cancel
	c.activeMu.Unlock()
	return ctx, func() {
		c.activeMu.Lock()
		c.cancel = nil
		c.activeMu.Unlock()
		cancel()
		c.mu.Unlock()
	}, nil
}

var shared = sync.OnceValue(func() *Client { return &Client{} })

// Shared is the one client of this process, so the identity store and the
// token store share one enbu.exe.
func Shared() *Client { return shared() }

// Exec starts path as the bridge server.
func Exec(path string) (*Conn, error) {
	return start(exec.Command(path, "identity", "bridge", "--stdio"))
}

// start starts cmd, a bridge server.
func start(cmd *exec.Cmd) (*Conn, error) {
	path := cmd.Path
	cmd.Stderr = os.Stderr // TPM messages
	w, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	r, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("could not start the Windows %s (%s): %w; %s", exe, path, err, interopHint)
	}
	return &Conn{
		R: r, W: w,
		Close: func() error {
			_ = w.Close()
			return waitOrKill(cmd, clock.New(), closeGrace)
		},
		abort: func() { _ = cmd.Process.Kill() },
	}, nil
}

// closeGrace is how long enbu.exe gets to exit after its stdin closes. One
// stuck on a hung TPM call is killed after it, so the WSL command can always
// end.
var closeGrace = 5 * time.Second

func waitOrKill(cmd *exec.Cmd, c clock.Clock, grace time.Duration) error {
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	timer := c.NewTimer(grace)
	defer timer.Stop()
	select {
	case err := <-done:
		return err
	case <-timer.Chan():
		_ = cmd.Process.Kill()
		return <-done
	}
}

// dial leaves the stream lock promptly even if process startup is blocked in
// the OS. A connection that eventually opens after cancellation is discarded.
func (c *Client) dial(ctx context.Context) (*Conn, string, error) {
	if c.dialing != nil {
		select {
		case <-c.dialing:
		default:
			return nil, "", errors.New("the previous Windows bridge startup is still finishing")
		}
	}
	type result struct {
		conn *Conn
		path string
		err  error
	}
	done := make(chan result)
	finished := make(chan struct{})
	c.dialing = finished
	start := c.Dial
	go func() {
		defer close(finished)
		var r result
		if start != nil {
			r.conn, r.err = start(ctx)
		} else {
			r.path, r.err = Locate()
			if r.err == nil {
				r.err = ctx.Err()
			}
			if r.err == nil {
				r.conn, r.err = Exec(r.path)
			}
		}
		select {
		case done <- r:
		case <-ctx.Done():
			if r.conn != nil {
				r.conn.interrupt()
				if r.conn.Close != nil {
					_ = r.conn.Close()
				}
			}
		}
	}()
	select {
	case <-ctx.Done():
		return nil, "", ctx.Err()
	case r := <-done:
		<-finished
		return r.conn, r.path, r.err
	}
}

func (c *Conn) interrupt() {
	_ = c.R.Close()
	_ = c.W.Close()
	if c.abort != nil {
		c.abort()
	}
}

// connect starts the bridge and agrees on the protocol. A failure is an
// unavailable identity backend: inside WSL there is no other place for keys.
func (c *Client) connect(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if c.conn != nil {
		return nil
	}
	conn, path, err := c.dial(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return unavailable(err)
	}
	c.exe = path
	c.conn, c.enc, c.dec = conn, json.NewEncoder(conn.W), json.NewDecoder(conn.R)
	c.gen++
	var hello helloResult
	if err := c.roundTripContext(ctx, methodHello, helloParams{Protocol: Protocol}, &hello); err != nil {
		if ctx.Err() != nil {
			c.version = ""
			c.reset()
			return ctx.Err()
		}
		c.reset()
		if _, ok := errors.AsType[*remoteError](err); ok {
			return unavailable(err)
		}
		return unavailable(fmt.Errorf("the Windows %s did not answer the bridge (is it an older enbu? install the same version in Windows and in WSL): %w", exe, err))
	}
	if hello.Protocol != Protocol {
		c.reset()
		return unavailable(fmt.Errorf("%s: Windows %s %s speaks %d, this enbu speaks %d; install the same enbu version in Windows and in WSL", errIncompatibleProtocol, exe, hello.Version, hello.Protocol, Protocol))
	}
	c.version = hello.Version
	return nil
}

// Close ends the Windows process.
func (c *Client) Close() error {
	c.closeMu.Lock()
	defer c.closeMu.Unlock()
	c.activeMu.Lock()
	c.closing = true
	if c.cancel != nil {
		c.cancel()
	}
	c.activeMu.Unlock()
	_ = c.mu.acquire(context.Background())
	c.reset()
	c.activeMu.Lock()
	c.closing = false
	c.activeMu.Unlock()
	c.mu.Unlock()
	return nil
}
