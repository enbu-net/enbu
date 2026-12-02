package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	agecrypto "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

// keyRing holds what a session learned about resource keys: verified bundles,
// opened keys and their payloads, all by bundle digest. Bundles are immutable,
// so nothing here goes stale for the life of the session.
type keyRing struct {
	bundles  map[digest.Digest]*wsp.VerifiedKeys
	payloads map[digest.Digest]*wsp.KeysPayload
	keys     map[digest.Digest][]byte
	closed   map[digest.Digest]bool // bundles this device cannot open
	listed   map[string]bool        // resources whose bundles were all loaded
}

func (s *session) ring() *keyRing {
	if s.keys == nil {
		s.keys = &keyRing{bundles: map[digest.Digest]*wsp.VerifiedKeys{}, payloads: map[digest.Digest]*wsp.KeysPayload{},
			keys: map[digest.Digest][]byte{}, closed: map[digest.Digest]bool{}, listed: map[string]bool{}}
	}
	return s.keys
}

// errNoKey says this device holds no key that opens a bundle: it is not a
// reader of the bundle or of any bundle above it. It is the error decrypting
// for someone else gave before resources had keys, so callers that treat an
// unreadable revision as "not shared with this device yet" keep doing so.
// An operation that needs the content fails with CodeKeyNotShared: the policy
// may already let this device read, while no reader has wrapped the key for
// it yet.
func errNoKey(rev digest.Digest) error {
	return apperr.Wrap(apperr.CodeKeyNotShared, "the key of this environment is not shared with this device yet",
		fmt.Errorf("no key of this device opens key bundle %s: %w", rev, &agecrypto.NoIdentityMatchError{}), nil)
}

func (s *session) bundle(ctx context.Context, resource string, rev digest.Digest) (*wsp.VerifiedKeys, error) {
	r := s.ring()
	if k, ok := r.bundles[rev]; ok {
		return k, nil
	}
	k, err := wsp.FetchKeys(ctx, s.store, s.view, s.workspace, resource, rev)
	if errors.Is(err, storage.ErrNotFound) {
		// A signed State names it, so a missing bundle is lost data.
		return nil, wspError(fmt.Errorf("%w: key bundle %s is missing: %w", wsp.ErrRollback, rev, err))
	}
	if err != nil {
		return nil, wspError(err)
	}
	r.bundles[rev] = k
	return k, nil
}

// keysPayload returns nil without an error when the payload is one its
// author signed but nobody can use (it does not chain the parents the bundle
// names): any principal, a removed one too, can sign such a bundle, so it
// closes that route instead of stopping every read and write of the resource.
func (s *session) keysPayload(ctx context.Context, k *wsp.VerifiedKeys) (*wsp.KeysPayload, error) {
	r := s.ring()
	if p, ok := r.payloads[k.Digest]; ok {
		return p, nil
	}
	p, err := wsp.ReadKeysPayloadWith(ctx, s.store, s.app.Memory.controlMemo(), k)
	if errors.Is(err, wsp.ErrInvalid) && !errors.Is(err, storage.ErrCorrupt) {
		p, err = nil, nil
	}
	if err != nil {
		return nil, wspError(err)
	}
	r.payloads[k.Digest] = p
	return p, nil
}

// loadBundles reads every bundle of resource that storage lists into the ring.
func (s *session) loadBundles(ctx context.Context, resource string) error {
	all, err := wsp.LoadKeys(ctx, s.store, s.view, s.workspace, resource)
	if err != nil {
		return wspError(err)
	}
	r := s.ring()
	maps.Copy(r.bundles, all)
	r.listed[resource] = true
	return nil
}

// resourceKey opens the key of bundle rev of resource: directly when the key
// is wrapped for this device, otherwise through a bundle above it whose chain
// carries it, so a device that may read now reads the history too.
func (s *session) resourceKey(ctx context.Context, resource string, rev digest.Digest) ([]byte, error) {
	k, err := s.openKey(ctx, resource, rev, map[digest.Digest]bool{})
	if err != nil || k != nil {
		return k, err
	}
	if !s.ring().listed[resource] {
		if err := s.loadBundles(ctx, resource); err != nil {
			return nil, err
		}
		clear(s.ring().closed)
		if k, err = s.openKey(ctx, resource, rev, map[digest.Digest]bool{}); err != nil || k != nil {
			return k, err
		}
	}
	return nil, errNoKey(rev)
}

// openExtended opens the key of extended, the bundle an extension extends.
func (s *session) openExtended(ctx context.Context, resource string, extended digest.Digest, visiting map[digest.Digest]bool) ([]byte, error) {
	// Loading what storage lists reads every bundle through the head cache at
	// once; fetching them one by one along a chain of extensions would miss it
	// and ask storage for each.
	r := s.ring()
	if _, ok := r.bundles[extended]; !ok && !r.listed[resource] {
		if err := s.loadBundles(ctx, resource); err != nil {
			return nil, err
		}
	}
	return s.openKey(ctx, resource, extended, visiting)
}

// openKey returns nil without an error when no bundle the ring holds leads to
// the key of rev.
func (s *session) openKey(ctx context.Context, resource string, rev digest.Digest, visiting map[digest.Digest]bool) ([]byte, error) {
	r := s.ring()
	if key, ok := r.keys[rev]; ok {
		return key, nil
	}
	if r.closed[rev] || visiting[rev] {
		return nil, nil
	}
	visiting[rev] = true
	k, err := s.bundle(ctx, resource, rev)
	if err != nil {
		return nil, err
	}
	if key, err := s.ownKey(ctx, k); err != nil || key != nil {
		if key != nil {
			r.keys[rev] = key
		}
		return key, err
	}
	// An extension has the key of the bundle it extends.
	if k.Extends != "" {
		key, err := s.openExtended(ctx, resource, k.Extends, visiting)
		if err != nil {
			return nil, err
		}
		if key != nil && k.Opens(key) {
			r.keys[rev] = key
			return key, nil
		}
	}
	// Every child bundle carries the key of rev, sealed with its own, or is
	// an extension with the same key.
	for _, child := range s.children(resource, rev) {
		ck, err := s.openKey(ctx, resource, child.Digest, visiting)
		if err != nil {
			return nil, err
		}
		if ck == nil {
			continue
		}
		key, err := s.keyFromChild(ctx, k, rev, child, ck)
		if err != nil {
			return nil, err
		}
		if key != nil {
			r.keys[rev] = key
			return key, nil
		}
	}
	r.closed[rev] = true
	return nil, nil
}

// ownKey is the key of k from this device's own wrap, or nil when k has none
// that opens it.
func (s *session) ownKey(ctx context.Context, k *wsp.VerifiedKeys) ([]byte, error) {
	if s.id == nil || s.signer == nil || !k.Reads(s.self()) {
		return nil, nil
	}
	key, err := s.unwrap(ctx, k)
	if err != nil || key == nil || !k.Opens(key) {
		return nil, err
	}
	return key, nil
}

// keyFromChild opens the key of k, the bundle rev, from child, whose key is
// ck: an extension of rev has the same key, and any other child carries it
// sealed in its chain. It returns nil when child does not lead to it.
func (s *session) keyFromChild(ctx context.Context, k *wsp.VerifiedKeys, rev digest.Digest, child *wsp.VerifiedKeys, ck []byte) ([]byte, error) {
	if child.Extends == rev {
		if k.Opens(ck) {
			return ck, nil
		}
		return nil, nil
	}
	p, err := s.keysPayload(ctx, child)
	if err != nil || p == nil {
		return nil, err
	}
	for _, c := range p.Chain {
		if c.Parent != rev {
			continue
		}
		// Any principal, a removed one too, can sign a bundle naming rev
		// as a parent; only the key rev signed for counts.
		key, err := wsp.OpenParent(ck, c)
		if err != nil || !k.Opens(key) {
			return nil, nil //nolint:nilerr // a chain entry that does not open rev's key leads nowhere
		}
		return key, nil
	}
	return nil, nil
}

// unwrap opens the key wrapped for this device, or returns nil when the
// bundle's author listed this device without wrapping a usable key for it.
// The caller checks it is the key the bundle commits to.
func (s *session) unwrap(ctx context.Context, k *wsp.VerifiedKeys) ([]byte, error) {
	p, err := s.keysPayload(ctx, k)
	if err != nil || p == nil {
		return nil, err
	}
	wrapped, ok := p.WrappedFor(k, s.self())
	if !ok {
		return nil, nil
	}
	// The bundle still comes from storage every time; only opening this
	// device's wrap, the identity's work, is remembered.
	memory := s.app.Memory.keyMemory()
	if key := memory.get(string(k.Digest), s.self()); key != nil && k.Opens(key) {
		return key, nil
	}
	key, err := age.Decrypt(wrapped, s.id)
	if err == nil && k.Opens(key) {
		memory.put(string(k.Digest), s.self(), key)
	}
	var noMatch *agecrypto.NoIdentityMatchError
	switch {
	case err == nil:
		return key, nil
	case errors.As(err, &noMatch):
		return nil, nil
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case !s.authorIsCurrent(k), !wellFormedAge(wrapped):
		// Its author wrapped nothing this identity can use: a removed member
		// cannot stop anyone with a bundle, and a malformed wrap is the
		// author's doing, not this device's. A current member's well-formed
		// wrap that fails is this device's identity failing, so it stops.
		return nil, nil
	default:
		return nil, err
	}
}

func (s *session) authorIsCurrent(k *wsp.VerifiedKeys) bool {
	return s.head != nil && wsp.KeysAuthorIsCurrent(s.view, s.head, k)
}

// wellFormedAge reports whether b starts with an age header that parses.
func wellFormedAge(b []byte) bool {
	_, err := agecrypto.ExtractHeader(bytes.NewReader(b))
	return err == nil
}

// children lists the bundles of resource in the ring that name rev as a parent.
func (s *session) children(resource string, rev digest.Digest) []*wsp.VerifiedKeys {
	var out []*wsp.VerifiedKeys
	for _, k := range s.ring().bundles {
		if k.Resource == resource && slices.Contains(k.Parents, rev) {
			out = append(out, k)
		}
	}
	slices.SortFunc(out, func(a, b *wsp.VerifiedKeys) int {
		switch {
		case a.Digest < b.Digest:
			return -1
		case a.Digest > b.Digest:
			return 1
		}
		return 0
	})
	return out
}

// seal encrypts the plaintext of a new revision of resource.
func (s *session) seal(ctx context.Context, resource string, plaintext []byte) (*wsp.VerifiedKeys, []byte, error) {
	k, key, err := s.writeKeys(ctx, resource)
	if err != nil {
		return nil, nil, err
	}
	nonce, err := s.app.random(wsp.NonceSize)
	if err != nil {
		return nil, nil, err
	}
	ciphertext, err := wsp.Seal(key, plaintext, wsp.StateAD(k.Digest), nonce)
	if err != nil {
		return nil, nil, err
	}
	return k, ciphertext, nil
}

// open decrypts the ciphertext of a verified revision.
func (s *session) open(ctx context.Context, st *wsp.VerifiedState, ciphertext []byte) ([]byte, error) {
	key, err := s.resourceKey(ctx, st.Resource, st.Keys)
	if err != nil {
		return nil, err
	}
	plaintext, err := wsp.Open(key, ciphertext, wsp.StateAD(st.Keys))
	if err != nil {
		// A member signed it, so this is no forgery to skip; the content is lost.
		return nil, fmt.Errorf("decrypting revision %s: %w", st.Digest, err)
	}
	return plaintext, nil
}
