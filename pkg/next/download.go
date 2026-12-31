package next

import (
	"context"
	"errors"

	wire "github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// Only persistent device stores opt in. The cache is not authority for a
// version or an ACL. It holds a single stream of untrusted ciphertext.
// Export reopens the current view first and copyValue authenticates every
// piece and checks the complete plaintext digest, including cached input.
type downloadCache interface {
	BeginDownload(id ID) error
	ReadDownload(key string) ([]byte, error)
	SaveDownload(key string, data []byte) error
	ClearDownload() error
}

func (c *Client) resumeDownload(ctx context.Context, v *wire.ArtifactValue) (chunkReader, func(error)) {
	remote, noop := c.reader(ctx), func(error) {}
	cache, ok := c.local.(downloadCache)
	if !ok || v == nil {
		return remote, noop
	}
	x, err := descriptor(v)
	if err != nil || x == nil {
		return remote, noop
	}
	clear(x.Key)
	if x.Size <= ChunkSize || cache.BeginDownload(x.ID) != nil {
		return remote, noop
	}
	enabled := true
	return func(k string) ([]byte, error) {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if enabled {
				if raw, err := cache.ReadDownload(k); err == nil {
					return raw, nil
				}
			}
			data, err := remote(k)
			if err == nil && enabled && len(data) <= ChunkSize+64 && cache.SaveDownload(k, data) != nil {
				// Leave room for the destination on a nearly full device.
				enabled = false
				_ = cache.ClearDownload()
			}
			return data, err
		}, func(err error) {
			if err == nil || errors.Is(err, ErrInvalid) {
				_ = cache.ClearDownload()
			}
		}
}

func (c *Client) DiscardDownload() error {
	if cache, ok := c.local.(downloadCache); ok {
		return cache.ClearDownload()
	}
	return nil
}
