package winbridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"filippo.io/age"
	"github.com/enbu-net/enbu/pkg/identity"
)

func (c *Client) roundTripContext(ctx context.Context, method string, params, result any) error {
	conn := c.conn
	// Interrupt only this connection. The callback never takes the client
	// lock, which remains held until the protocol read returns.
	interrupted := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		conn.interrupt()
		close(interrupted)
	})
	err := c.roundTrip(method, params, result)
	if !stop() {
		<-interrupted
		return ctx.Err()
	}
	return err
}

func unavailable(err error) error {
	return &identity.UnavailableError{Reason: "WSL keeps enbu's keys in Windows: " + err.Error(), Err: err}
}

// CheckProtocol verifies the version before starting sign-in.
func (c *Client) CheckProtocol(ctx context.Context) error {
	request, done, err := c.begin(ctx)
	if err != nil {
		return err
	}
	defer done()
	err = c.connect(request)
	if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
		return unavailable(fmt.Errorf("waiting for the Windows bridge handshake: %w", err))
	}
	return err
}

func (c *Client) call(ctx context.Context, method string, params, result any) error {
	_, err := c.open(ctx, method, params, result)
	return err
}

// open is call for a request that opens handles: it also returns the
// connection they belong to.
func (c *Client) open(ctx context.Context, method string, params, result any) (uint64, error) {
	ctx, done, err := c.begin(ctx)
	if err != nil {
		return 0, err
	}
	defer done()
	if err := c.connect(ctx); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return 0, unavailable(err)
		}
		return 0, err
	}
	return c.gen, c.send(ctx, method, params, result)
}

// callHandle uses a handle opened on connection gen. After enbu.exe restarted,
// the same number may name another key, so the call is refused instead.
func (c *Client) callHandle(gen uint64, method string, params, result any) error {
	ctx, done, err := c.begin(context.Background())
	if err != nil {
		return err
	}
	defer done()
	if c.conn == nil || c.gen != gen {
		return unavailable(fmt.Errorf("the Windows %s restarted, and the key this command opened is closed; run the command again", exe))
	}
	return c.send(ctx, method, params, result)
}

func (c *Client) send(ctx context.Context, method string, params, result any) error {
	err := c.roundTripContext(ctx, method, params, result)
	var remote *remoteError
	if err != nil && !errors.As(err, &remote) && !errors.Is(err, age.ErrIncorrectIdentity) {
		// The stream broke: start again on the next call.
		c.reset()
		if errors.Is(err, context.Canceled) {
			return err
		}
		return unavailable(fmt.Errorf("the Windows %s stopped answering: %w", exe, err))
	}
	return err
}

func (c *Client) roundTrip(method string, params, result any) error {
	c.next++
	raw, err := json.Marshal(params)
	if err != nil {
		return err
	}
	if err := c.enc.Encode(request{ID: c.next, Method: method, Params: raw}); err != nil {
		return err
	}
	var resp response
	if err := c.dec.Decode(&resp); err != nil {
		return err
	}
	if resp.ID != c.next {
		return fmt.Errorf("bridge answered request %d, expected %d", resp.ID, c.next)
	}
	if resp.Error != nil {
		return resp.Error.decode()
	}
	if result == nil {
		return nil
	}
	return json.Unmarshal(resp.Result, result)
}

func (c *Client) reset() {
	if c.conn != nil && c.conn.Close != nil {
		_ = c.conn.Close()
	}
	c.conn, c.enc, c.dec = nil, nil, nil
}
