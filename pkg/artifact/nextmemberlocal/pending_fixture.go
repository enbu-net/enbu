//go:build fixture

package nextmemberlocal

import (
	"bytes"
	"context"
)

// StageSignedBytesCrashFixture exercises the actual rooted store's
// write boundary in a subprocess with independently signed fixture
// bytes prepared by the parent. This test-only raw hook is not an
// authorization proof or available in normal builds.
func (s *Store) StageSignedBytesCrashFixture(ctx context.Context, raw []byte, before, after func() error) error {
	return s.stage(ctx, raw, before, after)
}

// CompleteSignedBytesCrashFixture tests only the actual mechanical
// exact-byte cleanup boundary after the parent established real
// observed publication. The normal Complete requires opaque proof.
func (s *Store) CompleteSignedBytesCrashFixture(ctx context.Context, raw []byte, before, after func() error) error {
	return s.complete(ctx, func(v []byte) bool { return bytes.Equal(v, raw) }, before, after)
}
