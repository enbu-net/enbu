package simulation

import (
	"context"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"sync"

	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/opencontainers/go-digest"
)

var ErrOffline = errors.New("simulated network partition")

// ErrCrash aborts application control flow at a recorded storage boundary. The
// harness catches only this sentinel and recreates the App from durable fixtures.
var ErrCrash = errors.New("simulated device crash")

func catchCrash(run func() error) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			if crash, ok := recovered.(error); ok && errors.Is(crash, ErrCrash) {
				err = ErrCrash
			} else {
				panic(recovered)
			}
		}
	}()
	return run()
}

// Fault targets an exact occurrence at an external boundary, rather than a
// wall-clock duration. After is meaningful for writes: durable effect, lost reply.
// A fault armed on a device's first store meets its calls to any storage
// the workspace moved to as well, counted together, unless Home keeps it to
// the first store.
type Fault struct {
	Method string
	At     int
	Mode   string
	Home   bool `json:",omitempty"`
}
type Store struct {
	mu sync.Mutex
	// advance runs before every boundary, with its method.
	advance func(method string)
	storage.Store
	Actor     *Actor
	Tape      *Tape
	Device    int
	Fault     Fault
	calls     map[string]int
	ordinal   int
	faultHits int
	listings  map[string][]digest.Digest
	requests  []storage.RequestRef // the last request listing, for a stale one
	cancel    context.CancelFunc
	// Location names a storage other than the device's first one, and home
	// is that first one, whose scheduling actor this view shares.
	Location string
	home     *Store
}

func (s *Store) effect(method string, input any, f func(string) (any, error)) error {
	f0 := s
	if s.home != nil && !s.home.Fault.Home {
		f0 = s.home
	}
	run := func() error {
		f0.mu.Lock()
		defer f0.mu.Unlock()
		if s.advance != nil {
			s.advance(method)
		}
		if f0.calls == nil {
			f0.calls = map[string]int{}
		}
		f0.calls[method]++
		f0.ordinal++
		occurrence := f0.calls[method]
		if f0.Fault.Method == "*" {
			occurrence = f0.ordinal
		}
		mode := ""
		if (f0.Fault.Method == method || f0.Fault.Method == "*") && (f0.Fault.At == 0 || f0.Fault.At == occurrence) {
			mode = f0.Fault.Mode
			f0.faultHits++
		}
		in := struct {
			Device   int
			Location string `json:",omitempty"`
			Method   string
			Input    any
			Mode     string
		}{s.Device, s.Location, method, input, mode}
		if e := s.Tape.Observe("storage-request", nil, in); e != nil {
			return e
		}
		if mode == "context-before" || mode == "context-after" {
			if f0.cancel == nil {
				return fmt.Errorf("context cancellation fault has no operation cancel function")
			}
			if mode == "context-before" {
				f0.cancel()
			}
		}
		out, e := f(mode)
		if mode == "context-after" {
			f0.cancel()
			if e == nil {
				e = context.Canceled
			}
		}
		code := ""
		switch {
		case e == nil:
		case errors.Is(e, ErrOffline):
			code = "offline"
		case errors.Is(e, storage.ErrNotFound):
			code = "not-found"
		case errors.Is(e, storage.ErrCorrupt):
			code = "corrupt"
		case errors.Is(e, context.Canceled):
			code = "canceled"
		case errors.Is(e, io.ErrUnexpectedEOF):
			code = "short-read"
		default:
			code = fmt.Sprintf("%T:%v", e, e)
		}
		// Responses carry whole objects; their digest tells a replay apart as
		// well and keeps the recording small.
		response, me := responseDigest(out)
		if me != nil {
			return me
		}
		if te := s.Tape.Observe("storage-response", nil, struct {
			Output string
			Error  string
		}{response, code}); te != nil {
			return te
		}
		return e
	}
	var err error
	actor := s.Actor
	if s.home != nil {
		actor = s.home.Actor
	}
	if actor != nil {
		err = actor.Boundary(method, run)
	} else {
		err = run()
	}
	if errors.Is(err, ErrCrash) {
		panic(ErrCrash)
	}
	return err
}
func before(ctx context.Context, mode string) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	if mode == "crash-before" {
		return ErrCrash
	}
	if mode == "before" || mode == "partition" {
		return ErrOffline
	}
	if mode == "cancel" {
		return context.Canceled
	}
	return nil
}
func (s *Store) Publish(ctx context.Context, o storage.Object) error {
	// A key bundle is its own boundary, so faults and holds on "publish" keep
	// meaning the revision a write publishes, and a scenario can aim at the
	// key rotation that precedes it with "publish-keys".
	method := "publish"
	if o.Kind == storage.KindKeys {
		method = "publish-keys"
	}
	// The request names the object and the digests of its bytes: the same
	// tells a replay apart, without encoding the payload at every publish.
	request := struct {
		Kind          storage.Kind
		Scope         string
		Rev           digest.Digest
		Head, Payload string
	}{o.Kind, o.Scope, o.Rev, bytesDigest(o.Head), bytesDigest(o.Payload)}
	return s.effect(method, request, func(mode string) (any, error) {
		if e := before(ctx, mode); e != nil {
			return nil, e
		}
		e := s.Store.Publish(ctx, o)
		if e == nil && mode == "after" {
			e = ErrOffline
		}
		if e == nil && mode == "crash-after" {
			e = ErrCrash
		}
		return nil, e
	})
}
func (s *Store) FetchHead(ctx context.Context, k storage.Kind, scope string, r digest.Digest) (out []byte, err error) {
	err = s.effect("head", []any{k, scope, r}, func(mode string) (any, error) {
		if e := before(ctx, mode); e != nil {
			return nil, e
		}
		var e error
		out, e = s.Store.FetchHead(ctx, k, scope, r)
		if mode == "missing" {
			out = nil
			e = storage.ErrNotFound
		}
		// A backend checks a head against its name (storage.Store), so
		// damage in transit reads as a corrupt object, not as other bytes.
		if mode == "corrupt" && e == nil {
			out = nil
			e = storage.ErrCorrupt
		}
		return out, e
	})
	return out, err
}
func (s *Store) OpenPayload(ctx context.Context, k storage.Kind, scope string, r digest.Digest) (io.ReadCloser, error) {
	var data []byte
	short := false
	e := s.effect("blob", []any{k, scope, r}, func(mode string) (any, error) {
		if e := before(ctx, mode); e != nil {
			return nil, e
		}
		rc, e := s.Store.OpenPayload(ctx, k, scope, r)
		if e != nil {
			return nil, e
		}
		data, e = storage.ReadAll(rc, math.MaxInt64)
		_ = rc.Close()
		if mode == "corrupt" && len(data) > 0 {
			data[0] ^= 1
		}
		if mode == "missing" {
			return nil, storage.ErrNotFound
		}
		short = mode == "short"
		return payloadResponse{data, short}, e
	})
	if e != nil {
		return nil, e
	}
	if short {
		return &brokenReader{data: data[:len(data)/2]}, nil
	}
	return storage.BytesPayload(data), nil
}

type brokenReader struct{ data []byte }

func (r *brokenReader) Read(p []byte) (int, error) {
	if len(r.data) == 0 {
		return 0, io.ErrUnexpectedEOF
	}
	n := copy(p, r.data)
	r.data = r.data[n:]
	return n, nil
}
func (*brokenReader) Close() error { return nil }
func (s *Store) Discover(ctx context.Context, k storage.Kind, scope string) (out []digest.Digest, err error) {
	err = s.effect("discover", []any{k, scope}, func(mode string) (any, error) {
		if e := before(ctx, mode); e != nil {
			return nil, e
		}
		var e error
		out, e = s.Store.Discover(ctx, k, scope)
		key := string(k) + scope
		if s.listings == nil {
			s.listings = map[string][]digest.Digest{}
		}
		if mode == "stale" {
			out = append([]digest.Digest(nil), s.listings[key]...)
		} else {
			s.listings[key] = append([]digest.Digest(nil), out...)
		}
		return out, e
	})
	return out, err
}
func (s *Store) DiscoverRequests(ctx context.Context) (out []storage.RequestRef, err error) {
	err = s.effect("discover", []any{storage.KindRequest}, func(mode string) (any, error) {
		if e := before(ctx, mode); e != nil {
			return nil, e
		}
		var e error
		out, e = s.Store.DiscoverRequests(ctx)
		if mode == "stale" {
			out = append([]storage.RequestRef(nil), s.requests...)
		} else {
			s.requests = append([]storage.RequestRef(nil), out...)
		}
		return out, e
	})
	return out, err
}
func (s *Store) Scopes(ctx context.Context) (out []string, err error) {
	err = s.effect("scopes", nil, func(mode string) (any, error) {
		if e := before(ctx, mode); e != nil {
			return nil, e
		}
		var e error
		out, e = s.Store.Scopes(ctx)
		if mode == "stale" {
			out = nil
		}
		return out, e
	})
	return out, err
}

func (s *Store) CanDelete() bool { return storage.CanDelete(s.Store) }

func (s *Store) Delete(ctx context.Context, k storage.Kind, scope string, r digest.Digest) error {
	return s.effect("delete", []any{k, scope, r}, func(mode string) (any, error) {
		if e := before(ctx, mode); e != nil {
			return nil, e
		}
		e := s.Store.Delete(ctx, k, scope, r)
		if e == nil && mode == "after" {
			e = ErrOffline
		}
		if e == nil && mode == "crash-after" {
			e = ErrCrash
		}
		return nil, e
	})
}
func (s *Store) Arm(f Fault) { s.Fault = f; s.calls = map[string]int{}; s.ordinal = 0; s.faultHits = 0 }

// payloadResponse is what OpenPayload records.
type payloadResponse struct {
	Data  []byte
	Short bool
}

func bytesDigest(b []byte) string {
	sum := sha512.Sum384(b)
	return hex.EncodeToString(sum[:])
}

// responseDigest is the digest a storage response is recorded as. Heads and
// payloads are hashed as they are; listings, small, through JSON.
func responseDigest(out any) (string, error) {
	switch v := out.(type) {
	case []byte:
		return bytesDigest(v), nil
	case payloadResponse:
		if v.Short {
			return "short:" + bytesDigest(v.Data), nil
		}
		return bytesDigest(v.Data), nil
	}
	// Hashed as it is encoded, never held whole: json.Marshal of the same
	// value with its trailing newline.
	h := sha512.New384()
	if err := json.NewEncoder(h).Encode(out); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
