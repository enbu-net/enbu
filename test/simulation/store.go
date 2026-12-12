package simulation

import (
	"context"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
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
type Fault struct {
	Method string
	At     int
	Mode   string
}
type Store struct {
	mu sync.Mutex
	storage.Store
	Actor     *Actor
	Tape      *Tape
	Device    int
	Fault     Fault
	calls     map[string]int
	ordinal   int
	faultHits int
	listings  map[string][]digest.Digest
	cancel    context.CancelFunc
}

func (s *Store) effect(method string, input any, f func(string) (any, error)) error {
	run := func() error {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.calls == nil {
			s.calls = map[string]int{}
		}
		s.calls[method]++
		s.ordinal++
		occurrence := s.calls[method]
		if s.Fault.Method == "*" {
			occurrence = s.ordinal
		}
		mode := ""
		if (s.Fault.Method == method || s.Fault.Method == "*") && (s.Fault.At == 0 || s.Fault.At == occurrence) {
			mode = s.Fault.Mode
			s.faultHits++
		}
		in := struct {
			Device int
			Method string
			Input  any
			Mode   string
		}{s.Device, method, input, mode}
		if e := s.Tape.Observe("storage-request", nil, in); e != nil {
			return e
		}
		if mode == "context-before" || mode == "context-after" {
			if s.cancel == nil {
				return fmt.Errorf("context cancellation fault has no operation cancel function")
			}
			if mode == "context-before" {
				s.cancel()
			}
		}
		out, e := f(mode)
		if mode == "context-after" {
			s.cancel()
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
	return s.write(ctx, "publish", []any{o.Kind, o.Rev, bytesDigest(o.Head)}, func() error { return s.Store.Publish(ctx, o) })
}

func (s *Store) FetchHead(ctx context.Context, k storage.Kind, r digest.Digest) (out []byte, err error) {
	err = s.effect("head", []any{k, r}, func(mode string) (any, error) {
		if e := before(ctx, mode); e != nil {
			return nil, e
		}
		var e error
		out, e = s.Store.FetchHead(ctx, k, r)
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

func (s *Store) Discover(ctx context.Context, k storage.Kind) (out []digest.Digest, err error) {
	err = s.effect("discover", []any{k}, func(mode string) (any, error) {
		if e := before(ctx, mode); e != nil {
			return nil, e
		}
		var e error
		out, e = s.Store.Discover(ctx, k)
		key := string(k)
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

func (s *Store) CanDelete() bool { return storage.CanDelete(s.Store) }

func (s *Store) Delete(ctx context.Context, k storage.Kind, r digest.Digest) error {
	return s.write(ctx, "delete", []any{k, r}, func() error { return s.Store.Delete(ctx, k, r) })
}

func (s *Store) write(ctx context.Context, method string, request any, apply func() error) error {
	return s.effect(method, request, func(mode string) (any, error) {
		if err := before(ctx, mode); err != nil {
			return nil, err
		}
		if err := apply(); err != nil {
			return nil, err
		}
		switch mode {
		case "after":
			return nil, ErrOffline
		case "crash-after":
			return nil, ErrCrash
		default:
			return nil, nil
		}
	})
}

func (s *Store) Arm(f Fault) { s.Fault = f; s.calls = map[string]int{}; s.ordinal = 0; s.faultHits = 0 }

func bytesDigest(b []byte) string {
	sum := sha512.Sum384(b)
	return hex.EncodeToString(sum[:])
}

// responseDigest is the digest a storage response is recorded as. Heads
// are hashed as they are; listings, small, through JSON.
func responseDigest(out any) (string, error) {
	if data, ok := out.([]byte); ok {
		return bytesDigest(data), nil
	}
	// Hashed as it is encoded, never held whole: json.Marshal of the same
	// value with its trailing newline.
	h := sha512.New384()
	if err := json.NewEncoder(h).Encode(out); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
