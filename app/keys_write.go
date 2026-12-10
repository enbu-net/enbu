package app

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/protocol"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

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
		Control: s.head.Digest, Readers: ids, Payload: digest.SHA384.FromBytes(data), KeyCommit: base.KeyCommit, Author: s.self()}
	return s.publishKeys(ctx, &next, data, key)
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
	below, err := s.hiddenBundles(ctx, open)
	if err != nil {
		return nil, err
	}
	var heads []*wsp.VerifiedKeys
	for _, d := range slices.Sorted(maps.Keys(open)) {
		if !below[d] {
			heads = append(heads, open[d])
		}
	}
	return heads, nil
}

// hiddenBundles are the bundles of open that another bundle of open takes the
// place of.
func (s *session) hiddenBundles(ctx context.Context, open map[digest.Digest]*wsp.VerifiedKeys) (map[digest.Digest]bool, error) {
	r := s.ring()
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
	return below, nil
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
	next.Payload = digest.SHA384.FromBytes(data)
	return s.publishKeys(ctx, &next, data, key)
}

// publishKeys signs, checks and publishes a bundle whose key is key.
func (s *session) publishKeys(ctx context.Context, next *wsp.Keys, data, key []byte) (*wsp.VerifiedKeys, []byte, error) {
	resource := next.Resource
	blob, err := wsp.SignKeys(*next, s.signer)
	if err != nil {
		return nil, nil, err
	}
	rev := digest.SHA384.FromBytes(blob)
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
