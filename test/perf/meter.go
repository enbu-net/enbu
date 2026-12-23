// Package perf measures real Artifact operations against an in-memory Store.
package perf

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/opencontainers/go-digest"
)

// meter is a storage.Store that counts requests and bytes.
type meter struct {
	storage.Store
	requests, up, down atomic.Int64
}

// usage is what an operation asked of storage. Rounds are the waves of
// requests a person waits for one after another; Network is the modeled
// time on the line (round trips plus transfers), zero in memory.
type usage struct {
	Requests int64
	Up, Down int64 // bytes
	Rounds   int64
	Network  time.Duration
}

// remote is how long a person waits on the network: the modeled line
// time, or for the in-memory meter a typical round trip per request.
func (u usage) remote() time.Duration {
	if u.Network > 0 {
		return u.Network
	}
	return time.Duration(u.Rounds) * requestLatency
}

// counter is what measures storage use: the in-memory meter or the link.
type counter interface{ snapshot() usage }

func (m *meter) snapshot() usage {
	n := m.requests.Load()
	return usage{Requests: n, Up: m.up.Load(), Down: m.down.Load(), Rounds: n}
}

func (u usage) since(before usage) usage {
	return usage{
		Requests: u.Requests - before.Requests, Up: u.Up - before.Up, Down: u.Down - before.Down,
		Rounds: u.Rounds - before.Rounds, Network: u.Network - before.Network,
	}
}

func (m *meter) Publish(ctx context.Context, o storage.Object) error {
	m.requests.Add(1)
	m.up.Add(int64(len(o.Head)))
	return m.Store.Publish(ctx, o)
}

func (m *meter) FetchHead(ctx context.Context, kind storage.Kind, rev digest.Digest) ([]byte, error) {
	m.requests.Add(1)
	head, err := m.Store.FetchHead(ctx, kind, rev)
	m.down.Add(int64(len(head)))
	return head, err
}

func (m *meter) Discover(ctx context.Context, kind storage.Kind) ([]digest.Digest, error) {
	m.requests.Add(1)
	return m.Store.Discover(ctx, kind)
}

func (m *meter) Delete(ctx context.Context, kind storage.Kind, rev digest.Digest) error {
	m.requests.Add(1)
	return m.Store.Delete(ctx, kind, rev)
}

// result is one measured operation.
type result struct {
	Name    string
	Members int
	Took    time.Duration
	Usage   usage
}
