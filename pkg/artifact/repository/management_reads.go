package repository

import (
	"bytes"
	"context"
	"sync"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/storage"
)

// WithManagementReads starts a fresh byte cache for a single operation on one
// workspace. Only fully checked, paged Control and Keys wire bytes are reused.
// Discovery, table reads, signature checks, authorization and key unwrapping
// still run on every open. Do not retain this context across operations.
func WithManagementReads(ctx context.Context) context.Context {
	return context.WithValue(ctx, managementReadKey{}, &managementReads{})
}

type managementReadKey struct{}

type managementRef struct {
	kind storage.Kind
	id   artifact.Digest
}

// Each entry is larger than one MiB. Once full, further reads simply bypass
// the cache; the budget is not a limit on the size of a valid statement.
const managementReadBudget = 16 << 20

type managementReads struct {
	mu     sync.Mutex
	frames map[managementRef][]byte
	used   int
}

func (m *managementReads) lookup(ref managementRef) []byte {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	frame := m.frames[ref]
	m.mu.Unlock()
	return bytes.Clone(frame)
}

func (m *managementReads) remember(ref managementRef, frame []byte) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(frame) > managementReadBudget-m.used || m.frames[ref] != nil {
		return
	}
	if m.frames == nil {
		m.frames = make(map[managementRef][]byte)
	}
	m.frames[ref] = bytes.Clone(frame)
	m.used += len(frame)
}
