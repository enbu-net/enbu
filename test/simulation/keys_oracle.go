package simulation

import (
	"context"
	"fmt"
	"maps"
	"slices"

	agecrypto "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

// decryptWith decrypts a revision the way someone holding only id could, with
// no help from the app: every key bundle storage holds for the resource is
// tried, whatever readers it claims, and every key a reachable bundle chains
// is followed. It is the oracle for who can read what, so it trusts nothing
// the app decides. A revision whose key id cannot reach fails with
// *age.NoIdentityMatchError.
func decryptWith(ctx context.Context, store storage.Store, view *wsp.ControlView, st *wsp.VerifiedState, id agecrypto.Identity) ([]byte, error) {
	ciphertext, err := wsp.ReadCiphertext(ctx, store, st)
	if err != nil {
		return nil, err
	}
	keys, err := reachableKeys(ctx, store, view, st.Workspace, st.Resource, id)
	if err != nil {
		return nil, err
	}
	key, ok := keys[st.Keys]
	if !ok {
		return nil, fmt.Errorf("key bundle %s: %w", st.Keys, &agecrypto.NoIdentityMatchError{})
	}
	return wsp.Open(key, ciphertext, wsp.StateAD(st.Keys))
}

// reachableKeys returns every resource key id opens, directly or by a chain.
func reachableKeys(ctx context.Context, store storage.Store, view *wsp.ControlView, workspace, resource string, id agecrypto.Identity) (map[digest.Digest][]byte, error) {
	bundles, err := wsp.LoadKeys(ctx, store, view, workspace, resource)
	if err != nil {
		return nil, err
	}
	return reachableKeysIn(ctx, store, bundles, id)
}

// reachableKeysIn is reachableKeys over bundles already listed, so a caller
// that picks heads from the same listing checks exactly those.
func reachableKeysIn(ctx context.Context, store storage.Store, bundles map[digest.Digest]*wsp.VerifiedKeys, id agecrypto.Identity) (map[digest.Digest][]byte, error) {
	payloads := map[digest.Digest]*wsp.KeysPayload{}
	keys := map[digest.Digest][]byte{}
	// Sorted, so the storage requests replay in the same order.
	for _, d := range slices.Sorted(maps.Keys(bundles)) {
		k := bundles[d]
		p, err := wsp.ReadKeysPayload(ctx, store, k)
		if err != nil {
			return nil, err
		}
		payloads[d] = p
		if key, err := age.DecryptAny(p.Wrapped, id); err == nil && k.Opens(key) {
			keys[d] = key
		}
	}
	for changed := true; changed; {
		changed = false
		for d, p := range payloads {
			// An extension has the key of the bundle it extends, both ways,
			// when the key is the one both commit to.
			if base := bundles[d].Extends; base != "" {
				bk, baseKnown := keys[base]
				ek, known := keys[d]
				switch {
				case !known && baseKnown && bundles[d].Opens(bk):
					keys[d], changed = bk, true
				case known && !baseKnown && bundles[base] != nil && bundles[base].Opens(ek):
					keys[base], changed = ek, true
				}
			}
			key, ok := keys[d]
			if !ok {
				continue
			}
			for _, c := range p.Chain {
				if _, known := keys[c.Parent]; known {
					continue
				}
				parent, err := wsp.OpenParent(key, c)
				if err != nil {
					return nil, err
				}
				// Only the key the parent bundle commits to counts, whoever
				// chained it.
				if pb, ok := bundles[c.Parent]; !ok || !pb.Opens(parent) {
					continue
				}
				keys[c.Parent], changed = parent, true
			}
		}
	}
	return keys, nil
}

// requireKeyHeadsClosed fails unless resource has a key head and id reaches
// none of them: whatever is written from now on is closed to id, although the
// revisions it read before stay readable with the keys it kept.
func requireKeyHeadsClosed(ctx context.Context, store storage.Store, view *wsp.ControlView, workspace, resource string, id agecrypto.Identity) error {
	bundles, err := wsp.LoadKeys(ctx, store, view, workspace, resource)
	if err != nil {
		return err
	}
	heads := wsp.KeyHeads(bundles)
	if len(heads) == 0 {
		return fmt.Errorf("%s has no key", resource)
	}
	reached, err := reachableKeysIn(ctx, store, bundles, id)
	if err != nil {
		return err
	}
	for _, h := range heads {
		if _, ok := reached[h.Digest]; ok {
			return fmt.Errorf("the newest key %s of %s still opens for a removed device", h.Digest, resource)
		}
	}
	return nil
}
