package storage

import (
	"bytes"
	"context"
	"crypto/sha512"
	"io"
	"testing"

	"github.com/opencontainers/go-digest"
)

// packStore holds published packs in memory: enough of a Store for
// LoadPacks.
type packStore struct {
	Store
	objects map[digest.Digest]Object
}

func (s *packStore) Publish(_ context.Context, o Object) error {
	s.objects[o.Rev] = o
	return nil
}

func (s *packStore) Discover(_ context.Context, kind Kind, scope string) ([]digest.Digest, error) {
	var out []digest.Digest
	for rev, o := range s.objects {
		if o.Kind == kind && o.Scope == scope {
			out = append(out, rev)
		}
	}
	return out, nil
}

func (s *packStore) FetchHead(_ context.Context, _ Kind, _ string, rev digest.Digest) ([]byte, error) {
	o, ok := s.objects[rev]
	if !ok {
		return nil, ErrNotFound
	}
	return o.Head, nil
}

func (s *packStore) OpenPayload(_ context.Context, _ Kind, _ string, rev digest.Digest) (io.ReadCloser, error) {
	o, ok := s.objects[rev]
	if !ok {
		return nil, ErrNotFound
	}
	return io.NopCloser(bytes.NewReader(o.Payload)), nil
}

// A pack is only a copy: one that is damaged, lies about its contents or
// holds heads under other names never loads.
func TestPacksThatLieDoNotLoad(t *testing.T) {
	t.Parallel()
	good := PackEntry{Kind: KindControl, Head: []byte("control one")}
	good.Rev = digest.SHA384.FromBytes(good.Head)
	payload := encodePackPayload([]PackEntry{good})
	for name, tc := range map[string]struct {
		head    packHead
		payload []byte
	}{
		"payload swapped": {packHead{total: 1, count: 1, payload: sha512.Sum384([]byte("other"))}, payload},
		"count lies":      {packHead{total: 2, count: 2, payload: sha512.Sum384(payload)}, payload},
		"missing base":    {packHead{total: 2, count: 1, base: digest.SHA384.FromString("base"), payload: sha512.Sum384(payload)}, payload},
		"kind of a scope": {packHead{total: 1, count: 1, payload: sha512.Sum384(append([]byte{'s'}, payload[1:]...))}, append([]byte{'s'}, payload[1:]...)},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := &packStore{objects: map[digest.Digest]Object{}}
			head := tc.head.encode()
			_ = s.Publish(t.Context(), Object{Kind: KindPack, Rev: digest.SHA384.FromBytes(head), Head: head, Payload: tc.payload})
			if p, err := LoadPacks(t.Context(), s, ""); err == nil {
				t.Fatalf("loaded %+v", p)
			}
		})
	}
	s := &packStore{objects: map[digest.Digest]Object{}}
	p, err := PublishPack(t.Context(), s, "", nil, []PackEntry{good})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := LoadPacks(t.Context(), s, ""); err != nil || got.Total() != 1 || got.Depth() != 1 || got.Total() != p.Total() {
		t.Fatalf("a good pack: %+v %v", got, err)
	}
}
