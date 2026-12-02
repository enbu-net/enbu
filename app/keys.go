package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	agecrypto "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/protocol"
	"github.com/enbu-net/enbu/pkg/signing"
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
	p, err := wsp.ReadKeysPayload(ctx, s.store, k)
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
	for d, k := range all {
		r.bundles[d] = k
	}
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
	if s.id != nil && s.signer != nil && k.Reads(s.self()) {
		key, err := s.unwrap(ctx, k)
		if err != nil {
			return nil, err
		}
		if key != nil && k.Opens(key) {
			r.keys[rev] = key
			return key, nil
		}
	}
	// An extension has the key of the bundle it extends.
	if k.Extends != "" {
		// Loading what storage lists reads every bundle through the head
		// cache at once; fetching them one by one along a chain of
		// extensions would miss it and ask storage for each.
		if _, ok := r.bundles[k.Extends]; !ok && !r.listed[resource] {
			if err := s.loadBundles(ctx, resource); err != nil {
				return nil, err
			}
		}
		key, err := s.openKey(ctx, resource, k.Extends, visiting)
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
		if child.Extends == rev {
			if k.Opens(ck) {
				r.keys[rev] = ck
				return ck, nil
			}
			continue
		}
		p, err := s.keysPayload(ctx, child)
		if err != nil {
			return nil, err
		}
		if p == nil {
			continue
		}
		for _, c := range p.Chain {
			if c.Parent != rev {
				continue
			}
			// Any principal, a removed one too, can sign a bundle naming rev
			// as a parent; only the key rev signed for counts.
			key, err := wsp.OpenParent(ck, c)
			if err != nil || !k.Opens(key) {
				break
			}
			r.keys[rev] = key
			return key, nil
		}
	}
	r.closed[rev] = true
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
	key, err := age.Decrypt(wrapped, s.id)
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

// keyInput gathers what protocol.PlanKeys decides on for resource. With open
// set it opens the head keys this device can (they are cached, and a write
// needs one of them anyway).
func (s *session) keyInput(ctx context.Context, resource string, readers []wsp.Principal, open bool) (protocol.KeyInput, error) {
	if err := s.loadBundles(ctx, resource); err != nil {
		return protocol.KeyInput{}, err
	}
	in := protocol.KeyInput{Readers: ids(readerIDs(readers)), Bundles: map[string]protocol.Bundle{}, Opens: map[string]bool{}}
	for d, k := range s.ring().bundles {
		if k.Resource == resource {
			in.Bundles[d.String()] = protocol.Bundle{ID: d.String(), Extends: k.Extends.String(), Readers: ids(k.Readers), Author: string(k.Author)}
		}
	}
	for _, h := range s.keyHeads(resource) {
		d := h.Digest.String()
		in.Heads = append(in.Heads, d)
		b := in.Bundles[d]
		b.AuthorCurrent = wsp.KeysAuthorIsCurrent(s.view, s.head, h)
		in.Bundles[d] = b
		if !open {
			continue
		}
		key, err := s.openKey(ctx, resource, h.Digest, map[digest.Digest]bool{})
		if err != nil {
			return protocol.KeyInput{}, err
		}
		in.Opens[d] = key != nil
	}
	slices.Sort(in.Heads)
	return in, nil
}

func ids(devices []signing.DeviceID) []string {
	out := make([]string, len(devices))
	for i, d := range devices {
		out[i] = string(d)
	}
	slices.Sort(out)
	return out
}

// writeKeys returns the bundle a new revision of resource is sealed with, and
// its key, as protocol.PlanKeys decides.
func (s *session) writeKeys(ctx context.Context, resource string) (*wsp.VerifiedKeys, []byte, error) {
	readers, err := s.readers(resource)
	if err != nil {
		return nil, nil, err
	}
	if !slices.ContainsFunc(readers, func(p wsp.Principal) bool { return p.ID == s.self() }) {
		return nil, nil, apperr.New(apperr.CodeAccessDenied, "you may not read this environment", nil)
	}
	in, err := s.keyInput(ctx, resource, readers, true)
	if err != nil {
		return nil, nil, err
	}
	plan := protocol.PlanKeys(in)
	r := s.ring()
	base := r.bundles[digest.Digest(plan.Base)]
	switch plan.Choice {
	case protocol.KeyReuse:
		return base, r.keys[base.Digest], nil
	case protocol.KeyExtend:
		added := slices.DeleteFunc(slices.Clone(readers), func(p wsp.Principal) bool {
			_, ok := slices.BinarySearch(plan.Added, string(p.ID))
			return !ok
		})
		return s.extendKeys(ctx, base, r.keys[base.Digest], added)
	default:
		return s.rotateKeys(ctx, resource, readers)
	}
}

// extendKeys publishes a bundle that wraps the key of base for added
// readers, and returns it with the key.
func (s *session) extendKeys(ctx context.Context, base *wsp.VerifiedKeys, key []byte, added []wsp.Principal) (*wsp.VerifiedKeys, []byte, error) {
	ids, wrapped, err := s.wrapKey(key, added)
	if err != nil {
		return nil, nil, err
	}
	data, err := wsp.EncodeKeysPayload(wsp.KeysPayload{Wrapped: wrapped})
	if err != nil {
		return nil, nil, err
	}
	next := wsp.Keys{Workspace: s.workspace, Resource: base.Resource, Parents: []digest.Digest{base.Digest}, Extends: base.Digest,
		Control: s.head.Digest, Readers: ids, Payload: digest.FromBytes(data), KeyCommit: base.KeyCommit, Author: s.self()}
	return s.publishKeys(ctx, next, data, key)
}

func readerIDs(readers []wsp.Principal) []signing.DeviceID {
	ids := make([]signing.DeviceID, len(readers))
	for i, p := range readers {
		ids[i] = p.ID
	}
	slices.Sort(ids)
	return ids
}

// wrapKey age-encrypts key for each reader on its own and returns the readers'
// IDs, sorted as a bundle lists them, with the wraps in the same order.
func (s *session) wrapKey(key []byte, readers []wsp.Principal) ([]signing.DeviceID, [][]byte, error) {
	readers = slices.Clone(readers)
	slices.SortFunc(readers, func(a, b wsp.Principal) int { return strings.Compare(string(a.ID), string(b.ID)) })
	ids := make([]signing.DeviceID, len(readers))
	wrapped := make([][]byte, len(readers))
	for i, p := range readers {
		w, err := s.app.encrypt(key, []string{p.Recipient})
		if err != nil {
			return nil, nil, err
		}
		ids[i], wrapped[i] = p.ID, w
	}
	return ids, wrapped, nil
}

// keyHeads are the head bundles of resource among those the ring holds.
func (s *session) keyHeads(resource string) []*wsp.VerifiedKeys {
	all := map[digest.Digest]*wsp.VerifiedKeys{}
	for d, k := range s.ring().bundles {
		if k.Resource == resource {
			all[d] = k
		}
	}
	return wsp.KeyHeads(all)
}

// openableHeads are the newest bundles of resource this device can open: the
// heads of the bundles it opens, so a head it cannot open (another reader
// set, or one a removed member planted) does not cut the history off the new
// key. A device that reads such a head may pass its history on later.
func (s *session) openableHeads(ctx context.Context, resource string) ([]*wsp.VerifiedKeys, error) {
	r := s.ring()
	open := map[digest.Digest]*wsp.VerifiedKeys{}
	for _, d := range slices.Sorted(maps.Keys(r.bundles)) {
		k := r.bundles[d]
		if k.Resource != resource {
			continue
		}
		key, err := s.openKey(ctx, resource, d, map[digest.Digest]bool{})
		if err != nil {
			return nil, err
		}
		if key != nil {
			open[d] = k
		}
	}
	// A bundle hides a parent only when its chain carries the key that
	// parent commits to: one a removed member signed, naming a head with an
	// entry that does not open it, must not take that head's place.
	below := map[digest.Digest]bool{}
	// Sorted, so the storage reads come in the same order every time.
	for _, d := range slices.Sorted(maps.Keys(open)) {
		// An extension has its base's key, so it hides its base, and chains
		// nothing.
		if e := open[d].Extends; e != "" {
			if base, ok := open[e]; ok && base.Opens(r.keys[d]) {
				below[e] = true
			}
			continue
		}
		p, err := s.keysPayload(ctx, open[d])
		if err != nil {
			return nil, err
		}
		if p == nil {
			continue
		}
		for _, c := range p.Chain {
			parent, ok := open[c.Parent]
			if !ok {
				continue
			}
			if key, err := wsp.OpenParent(r.keys[d], c); err == nil && parent.Opens(key) {
				below[c.Parent] = true
			}
		}
	}
	var heads []*wsp.VerifiedKeys
	for _, d := range slices.Sorted(maps.Keys(open)) {
		if !below[d] {
			heads = append(heads, open[d])
		}
	}
	return heads, nil
}

// rotateKeys publishes a new bundle of resource with a fresh key wrapped for
// readers. It carries the key of every head bundle this device can open, so
// whoever reads the new key can read everything before it.
func (s *session) rotateKeys(ctx context.Context, resource string, readers []wsp.Principal) (*wsp.VerifiedKeys, []byte, error) {
	key, err := s.app.random(wsp.KeySize)
	if err != nil {
		return nil, nil, err
	}
	var payload wsp.KeysPayload
	ids, wrapped, err := s.wrapKey(key, readers)
	if err != nil {
		return nil, nil, err
	}
	payload.Wrapped = wrapped
	next := wsp.Keys{Workspace: s.workspace, Resource: resource, Control: s.head.Digest, Readers: ids,
		KeyCommit: wsp.KeyCommitment(key), Author: s.self()}
	opened, err := s.openableHeads(ctx, resource)
	if err != nil {
		return nil, nil, err
	}
	for _, h := range opened {
		parent := s.ring().keys[h.Digest]
		nonce, err := s.app.random(wsp.NonceSize)
		if err != nil {
			return nil, nil, err
		}
		sealed, err := wsp.SealParent(key, parent, h.Digest, nonce)
		if err != nil {
			return nil, nil, err
		}
		next.Parents = append(next.Parents, h.Digest)
		payload.Chain = append(payload.Chain, wsp.ChainedKey{Parent: h.Digest, Sealed: sealed})
	}
	data, err := wsp.EncodeKeysPayload(payload)
	if err != nil {
		return nil, nil, err
	}
	next.Payload = digest.FromBytes(data)
	return s.publishKeys(ctx, next, data, key)
}

// publishKeys signs, checks and publishes a bundle whose key is key.
func (s *session) publishKeys(ctx context.Context, next wsp.Keys, data, key []byte) (*wsp.VerifiedKeys, []byte, error) {
	resource := next.Resource
	blob, err := wsp.SignKeys(next, s.signer)
	if err != nil {
		return nil, nil, err
	}
	rev := digest.FromBytes(blob)
	k, err := wsp.VerifyKeys(s.view, s.workspace, resource, rev, blob)
	if err != nil {
		return nil, nil, err
	}
	if err := s.store.Publish(ctx, storage.Object{Kind: storage.KindKeys, Scope: k.Scope(), Rev: rev, Head: blob, Payload: data}); err != nil {
		return nil, nil, fmt.Errorf("saving the environment key: %w", storageError(err))
	}
	r := s.ring()
	r.bundles[rev], r.keys[rev] = k, key
	return k, key, nil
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
