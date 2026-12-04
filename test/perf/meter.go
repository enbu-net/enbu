// Package perf measures how enbu behaves as a workspace grows: many devices
// joining, approved and removed one by one, environments re-keyed for every
// reader, concurrent writes merged, and history compacted. It runs the real
// application on in-memory storage and counts what each operation asks of
// storage, so the numbers do not depend on a network.
package perf

import (
	"bytes"
	"context"
	"errors"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/opencontainers/go-digest"
)

// meter is a storage.Store that counts requests and bytes.
type meter struct {
	storage.Store
	requests, up, down atomic.Int64
	objects            atomic.Int64 // in storage, for the cost of a listing
}

// usage is what an operation asked of storage.
type usage struct {
	Requests int64
	Up, Down int64 // bytes
}

func (m *meter) snapshot() usage {
	return usage{Requests: m.requests.Load(), Up: m.up.Load(), Down: m.down.Load()}
}

func (u usage) since(before usage) usage {
	return usage{Requests: u.Requests - before.Requests, Up: u.Up - before.Up, Down: u.Down - before.Down}
}

func (m *meter) Publish(ctx context.Context, o storage.Object) error {
	m.requests.Add(1)
	m.up.Add(int64(len(o.Head) + len(o.Payload)))
	err := m.Store.Publish(ctx, o)
	if err == nil {
		m.objects.Add(1)
	}
	return err
}

func (m *meter) FetchHead(ctx context.Context, kind storage.Kind, scope string, rev digest.Digest) ([]byte, error) {
	m.requests.Add(1)
	head, err := m.Store.FetchHead(ctx, kind, scope, rev)
	m.down.Add(int64(len(head)))
	return head, err
}

func (m *meter) OpenPayload(ctx context.Context, kind storage.Kind, scope string, rev digest.Digest) (io.ReadCloser, error) {
	m.requests.Add(1)
	r, err := m.Store.OpenPayload(ctx, kind, scope, rev)
	if err != nil {
		return nil, err
	}
	defer func() { _ = r.Close() }()
	payload, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	m.down.Add(int64(len(payload)))
	return io.NopCloser(bytes.NewReader(payload)), nil
}

// listPage is how many tags one listing request returns. The OCI store asks
// for 1000, and GHCR, the default storage, answers with about 100. An OCI
// listing pages through every tag of the repository, so it costs a request
// for each page of everything in storage.
const listPage = 100

func (m *meter) listing() { m.requests.Add(m.objects.Load()/listPage + 1) }

func (m *meter) Discover(ctx context.Context, kind storage.Kind, scope string) ([]digest.Digest, error) {
	m.listing()
	return m.Store.Discover(ctx, kind, scope)
}

// DiscoverRequests counts the pages of request names it reads: the listing
// starts at them.
func (m *meter) DiscoverRequests(ctx context.Context) ([]storage.RequestRef, error) {
	refs, err := m.Store.DiscoverRequests(ctx)
	m.requests.Add(int64(len(refs))/listPage + 1)
	return refs, err
}

func (m *meter) Scopes(ctx context.Context) ([]string, error) {
	m.listing()
	return m.Store.Scopes(ctx)
}

// session is the storage one operation opens. It counts listings as the OCI
// store makes them: once for the questions of an operation, again for a
// question asked twice, and on their own for join requests when nothing was
// listed yet (storage.Listing).
type session struct {
	*meter
	asked storage.Listing
}

func (m *meter) session() storage.Store { return &session{meter: m} }

func (s *session) list() ([]string, error) {
	s.listing()
	return nil, nil
}

func (s *session) Discover(ctx context.Context, kind storage.Kind, scope string) ([]digest.Digest, error) {
	question := string(kind) + "/" + scope
	if _, known := s.asked.Known(question); !known {
		if _, err := s.asked.Names(question, s.list); err != nil {
			return nil, err
		}
	}
	return s.Store.Discover(ctx, kind, scope)
}

func (s *session) DiscoverRequests(ctx context.Context) ([]storage.RequestRef, error) {
	if _, known := s.asked.Known("requests"); known {
		return s.Store.DiscoverRequests(ctx)
	}
	return s.meter.DiscoverRequests(ctx)
}

func (s *session) Scopes(ctx context.Context) ([]string, error) {
	if _, err := s.asked.Names("scopes", s.list); err != nil {
		return nil, err
	}
	return s.Store.Scopes(ctx)
}

func (m *meter) Delete(ctx context.Context, kind storage.Kind, scope string, rev digest.Digest) error {
	m.requests.Add(1)
	err := m.Store.Delete(ctx, kind, scope, rev)
	if err == nil {
		m.objects.Add(-1)
	}
	return err
}

// sizes is what storage holds of one kind of object.
type sizes struct {
	Objects   int
	Bytes     int64
	Largest   int64 // head plus payload of the largest object
	LargestHd int64 // the largest head
}

// footprint lists what storage holds, by kind.
func footprint(ctx context.Context, s storage.Store) (map[storage.Kind]*sizes, error) {
	out := map[storage.Kind]*sizes{}
	add := func(kind storage.Kind, scope string) error {
		var refs []storage.RequestRef
		if kind == storage.KindRequest {
			var err error
			if refs, err = s.DiscoverRequests(ctx); err != nil {
				return err
			}
		} else {
			revs, err := s.Discover(ctx, kind, scope)
			if err != nil {
				return err
			}
			for _, rev := range revs {
				refs = append(refs, storage.RequestRef{Scope: scope, Rev: rev})
			}
		}
		for _, ref := range refs {
			scope, rev := ref.Scope, ref.Rev
			head, err := s.FetchHead(ctx, kind, scope, rev)
			if err != nil {
				return err
			}
			n := int64(len(head))
			r, err := s.OpenPayload(ctx, kind, scope, rev)
			switch {
			case errors.Is(err, storage.ErrNotFound): // an object without a payload
			case err != nil:
				return err
			default:
				payload, err := io.ReadAll(r)
				if closeErr := r.Close(); err == nil {
					err = closeErr
				}
				if err != nil {
					return err
				}
				n += int64(len(payload))
			}
			z := out[kind]
			if z == nil {
				z = &sizes{}
				out[kind] = z
			}
			z.Objects++
			z.Bytes += n
			z.Largest = max(z.Largest, n)
			z.LargestHd = max(z.LargestHd, int64(len(head)))
		}
		return nil
	}
	for _, kind := range []storage.Kind{storage.KindControl, storage.KindRequest, storage.KindPack} {
		if err := add(kind, ""); err != nil {
			return nil, err
		}
	}
	scopes, err := s.Scopes(ctx)
	if err != nil {
		return nil, err
	}
	for _, scope := range scopes {
		for _, kind := range []storage.Kind{storage.KindState, storage.KindKeys, storage.KindCompaction, storage.KindPack} {
			if err := add(kind, scope); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

// result is one measured operation.
type result struct {
	Name    string
	Members int
	Took    time.Duration
	Usage   usage
}

// report collects results in the order they were measured.
type report struct {
	mu      sync.Mutex
	results []result
}

func (r *report) add(res result) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.results = append(r.results, res)
}

func (r *report) all() []result {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]result(nil), r.results...)
}
