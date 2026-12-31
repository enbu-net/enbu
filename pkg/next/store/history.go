package store

import (
	"context"
	"crypto/sha256"
	"strings"

	"github.com/enbu-net/enbu/pkg/next"
	"github.com/minio/minio-go/v7"
)

const controlPrefix = "r-"

func matches(key string, b []byte, expected next.ID) bool {
	return strings.HasPrefix(key, controlPrefix) && key != "r-00000000000000000000" && sha256.Sum256(b) == expected
}

func (m *Memory) RetireControl(ctx context.Context, key string, expected next.ID) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.data[key]
	if !ok {
		return next.ErrAbsent
	}
	if !matches(key, b, expected) {
		return next.ErrFork
	}
	delete(m.data, key)
	return nil
}

// S3 is required to provide strong reads and create-only PUTs in the
// dedicated prefix. No other operation reuses a closed slot.
func (s *S3) RetireControl(ctx context.Context, key string, expected next.ID) error {
	raw, err := s.Get(ctx, key)
	if err != nil {
		return err
	}
	if !matches(key, raw, expected) {
		return next.ErrFork
	}
	return s.client.RemoveObject(ctx, s.bucket, s.prefix+key, minio.RemoveObjectOptions{})
}
