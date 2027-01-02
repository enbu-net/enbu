package next

import (
	"context"
	"errors"
	"io"

	wire "github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// Creation and removal share one signed statement. A competing writer
// can create a conflict, but can never lose their version to this move.
type moveSource struct {
	_     struct{} `cbor:",toarray"`
	Name  string
	Token string
}

func (m *moveSource) equal(other *moveSource) bool {
	return m == other || m != nil && other != nil && m.Name == other.Name && m.Token == other.Token
}
func (m *moveSource) edits(dst Edit) []Edit {
	if m == nil {
		return []Edit{dst}
	}
	return []Edit{dst, {Name: m.Name, Expected: m.Token, Delete: true}}
}
func (c *Client) uploadView(ctx context.Context, s Scope, name string, m *moveSource) (*view, error) {
	if m != nil {
		return c.readView(ctx, s)
	}
	return c.fileView(ctx, s, name)
}

func (c *Client) Rename(ctx context.Context, s Scope, e Edit, to string) (ID, error) {
	if err := CheckFileName(to); err != nil {
		return ID{}, err
	}
	if to == e.Name || e.Resolve {
		return ID{}, ErrInvalid
	}
	v, err := c.review(ctx, s, e)
	if err != nil {
		return ID{}, err
	}
	defer v.close()
	heads := v.heads(e.Name)
	if len(heads) != 1 || v.live[heads[0]].Value == nil {
		return ID{}, ErrConflict
	}
	x := v.live[heads[0]].Value
	dst, err := c.vacantEdit(ctx, s, e.Anchor, to, e.Reuse)
	if err != nil {
		return ID{}, err
	}
	return c.republish(ctx, s, dst, x, &moveSource{Name: e.Name, Token: e.Expected})
}

func (c *Client) republish(ctx context.Context, s Scope, dst Edit, x *wire.ArtifactValue, move *moveSource) (ID, error) {
	child, cancel := context.WithCancel(ctx)
	r, w := io.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		// Pipe readers treat EOF as a successful end of input. Only
		// successful source verification may signal that to the uploader.
		err := copyValue(s, x, c.reader(child), w)
		if errors.Is(err, io.EOF) {
			err = io.ErrUnexpectedEOF
		}
		_ = w.CloseWithError(err)
	}()
	id, err := c.upload(ctx, s, dst, r, move)
	cancel()
	_ = r.Close()
	<-done
	return id, err
}
