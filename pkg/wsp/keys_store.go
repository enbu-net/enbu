package wsp

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/opencontainers/go-digest"
)

// FetchKeys fetches and verifies one bundle by name.
func FetchKeys(ctx context.Context, store storage.Store, view *ControlView, workspace, resource string, rev digest.Digest) (*VerifiedKeys, error) {
	blob, err := store.FetchHead(ctx, storage.KindKeys, storage.StateScope(workspace, resource), rev)
	if err != nil {
		return nil, err
	}
	return VerifyKeys(view, workspace, resource, rev, blob)
}

// maxKeys bounds how many bundles of one resource a load reads.
var maxKeys = 4096

// LoadKeys reads and verifies every bundle of a resource that storage lists.
// Damaged and unauthorized bundles are left out; they carry no authority.
func LoadKeys(ctx context.Context, store storage.Store, view *ControlView, workspace, resource string) (map[digest.Digest]*VerifiedKeys, error) {
	revs, err := store.Discover(ctx, storage.KindKeys, storage.StateScope(workspace, resource))
	if err != nil {
		return nil, err
	}
	if len(revs) > maxKeys {
		return nil, invalid("resource has too many key bundles")
	}
	out := map[digest.Digest]*VerifiedKeys{}
	scope := storage.StateScope(workspace, resource)
	heads := newHeadBatches(store, storage.KindKeys, scope, revs)
	for _, rev := range revs {
		blob, err := heads.fetch(ctx, rev, len(revs), nil)
		var k *VerifiedKeys
		if err == nil {
			// A bundle this process verified is not checked again; its
			// Control must still be in this view.
			if c := cachedKeys(rev); c != nil && c.Workspace == workspace && c.Resource == resource {
				if _, ok := view.Get(c.Control); ok {
					k = c
				}
			}
			if k == nil {
				if k, err = VerifyKeys(view, workspace, resource, rev, blob); err == nil {
					rememberKeys(k)
				}
			}
		}
		switch {
		case errors.Is(err, storage.ErrNotFound), errors.Is(err, storage.ErrCorrupt), errors.Is(err, ErrInvalid), errors.Is(err, ErrUnknownStateControl):
			continue
		case err != nil:
			return nil, err
		}
		out[rev] = k
	}
	return out, nil
}

// KeyHeads returns the bundles no other bundle among all names as a parent,
// sorted by digest.
func KeyHeads(all map[digest.Digest]*VerifiedKeys) []*VerifiedKeys {
	below := map[digest.Digest]bool{}
	for _, k := range all {
		for _, p := range k.Parents {
			below[p] = true
		}
	}
	var out []*VerifiedKeys
	for d, k := range all {
		if !below[d] {
			out = append(out, k)
		}
	}
	slices.SortFunc(out, func(a, b *VerifiedKeys) int { return compareDigests(a.Digest, b.Digest) })
	return out
}

// MaxKeysPayloadBytes bounds a bundle's payload.
const MaxKeysPayloadBytes = storage.MaxPayloadBytes

// ReadKeysPayload reads the payload of a verified bundle and checks it is the
// one the bundle names.
func ReadKeysPayload(ctx context.Context, store storage.Store, k *VerifiedKeys) (*KeysPayload, error) {
	data, err := storage.ReadPayload(ctx, store, storage.KindKeys, k.Scope(), k.Digest, MaxKeysPayloadBytes)
	if err != nil {
		return nil, err
	}
	if digest.FromBytes(data) != k.Payload {
		return nil, fmt.Errorf("%w: key payload does not match the signed bundle", storage.ErrCorrupt)
	}
	var p KeysPayload
	if err := decodeCanonical(data, &p); err != nil {
		return nil, err
	}
	if len(p.Wrapped) != len(k.Readers) {
		return nil, invalid("key payload does not wrap the key for every reader")
	}
	if k.Extends != "" {
		if len(p.Chain) != 0 {
			return nil, invalid("key payload of an extension chains a key")
		}
		return &p, nil
	}
	if len(p.Chain) != len(k.Parents) {
		return nil, invalid("key payload does not carry every parent key")
	}
	for i, c := range p.Chain {
		if c.Parent != k.Parents[i] {
			return nil, invalid("key payload does not carry every parent key")
		}
	}
	return &p, nil
}
