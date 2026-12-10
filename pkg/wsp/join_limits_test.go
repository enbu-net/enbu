package wsp

import (
	"bytes"
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
	"github.com/opencontainers/go-digest"
)

// junkRequests are n request names, newest first.
func junkRequests(n int, label string) []storage.RequestRef {
	refs := make([]storage.RequestRef, n)
	for i := range refs {
		refs[i] = storage.RequestRef{Scope: storage.RequestScope(int64(2_000_000_000 - i)), Rev: digest.SHA384.FromString(fmt.Sprintf("%s-%d", label, i))}
	}
	return refs
}

func listedRequests(refs []storage.RequestRef, fetch func(storage.RequestRef) ([]byte, error)) storage.Store {
	return storagetest.Wrap(storagetest.NewMemory(), storagetest.Hooks{
		Requests: func(context.Context, storage.Store) ([]storage.RequestRef, error) { return refs, nil },
		FetchHead: func(_ context.Context, _ storage.Store, _ storage.Kind, scope string, rev digest.Digest) ([]byte, error) {
			return fetch(storage.RequestRef{Scope: scope, Rev: rev})
		},
	})
}

// A flood beyond the budget leaves the oldest requests unread instead of
// failing, even when storage lists more than it should.
func TestJoinRequestFloodReadsOnlyTheNewest(t *testing.T) {
	t.Parallel()
	refs := junkRequests(storage.MaxRequestRefs+1, "junk")
	reads := 0
	store := listedRequests(refs, func(storage.RequestRef) ([]byte, error) {
		reads++
		return nil, storage.ErrNotFound
	})
	if requests, err := ListJoinRequests(context.Background(), store, testWorkspace); err != nil || len(requests) != 0 {
		t.Fatalf("request flood = %d requests, %v", len(requests), err)
	}
	if reads != storage.MaxRequestRefs {
		t.Fatalf("request flood fetched %d objects, want %d", reads, storage.MaxRequestRefs)
	}
}

func TestInvalidRequestBytesStillConsumeTheReadBudget(t *testing.T) {
	t.Parallel()
	blob := bytes.Repeat([]byte("!"), 1<<20)
	reads := 0
	store := listedRequests(junkRequests(40, "large-junk"), func(storage.RequestRef) ([]byte, error) {
		reads++
		return blob, nil
	})
	if requests, err := ListJoinRequests(context.Background(), store, testWorkspace); err != nil || len(requests) != 0 {
		t.Fatalf("invalid-byte flood = %d requests, %v", len(requests), err)
	}
	// 32 MiB is the aggregate budget. One fetched object can cross that budget,
	// but it must be left unparsed and no later object may be fetched.
	if reads != 33 {
		t.Fatalf("large invalid requests read %d MiB, want stop at 33", reads)
	}
}

func TestJoinRequestBudgetsPermitTheirExactBoundaries(t *testing.T) {
	t.Parallel()
	actor := newActor(t, false)
	at := time.Unix(1700000000, 0)
	valid, err := NewJoinRequest(testWorkspace, "", actor.p.Recipient, "", at, actor.signer)
	if err != nil {
		t.Fatal(err)
	}
	validRef := storage.RequestRef{Scope: storage.RequestScope(at.Unix()), Rev: digest.SHA384.FromBytes(valid)}
	for _, tc := range []struct {
		name        string
		count, size int
	}{{"reference-count", storage.MaxRequestRefs, 0}, {"aggregate-bytes", 33, 1 << 20}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			refs := junkRequests(tc.count, "boundary")
			refs[len(refs)-1] = validRef
			blob := bytes.Repeat([]byte("!"), tc.size)
			reads := 0
			store := listedRequests(refs, func(storage.RequestRef) ([]byte, error) {
				reads++
				if reads == tc.count {
					return valid, nil
				}
				if tc.size != 0 && reads == tc.count-1 {
					return blob[:tc.size-len(valid)], nil
				}
				return blob, nil
			})
			requests, err := ListJoinRequests(context.Background(), store, testWorkspace)
			if err != nil {
				t.Fatalf("budget boundary rejected: %v", err)
			}
			if len(requests) != 1 || requests[0].RequestRef != validRef || requests[0].DeviceID() != actor.p.ID || requests[0].Recipient != actor.p.Recipient {
				t.Fatal("exact budget boundary lost the final valid signed request")
			}
			if reads != tc.count {
				t.Fatalf("boundary fetched %d objects, want %d", reads, tc.count)
			}
		})
	}
}

// A request stored under another time than the one it was signed with is
// skipped: storage cannot move a request ahead of the others.
func TestJoinRequestUnderAnotherTimeIsSkipped(t *testing.T) {
	t.Parallel()
	actor := newActor(t, false)
	at := time.Unix(1700000000, 0)
	blob, err := NewJoinRequest(testWorkspace, "", actor.p.Recipient, "", at, actor.signer)
	if err != nil {
		t.Fatal(err)
	}
	moved := storage.RequestRef{Scope: storage.RequestScope(at.Unix() + 3600), Rev: digest.SHA384.FromBytes(blob)}
	store := listedRequests([]storage.RequestRef{moved}, func(storage.RequestRef) ([]byte, error) { return blob, nil })
	if requests, err := ListJoinRequests(context.Background(), store, testWorkspace); err != nil || len(requests) != 0 {
		t.Fatalf("a request under another time = %v, %v", requests, err)
	}
}
