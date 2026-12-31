package next

import (
	"context"
	"errors"
	"slices"
	"strings"

	envelope "github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	wire "github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/signing"
)

// Tickets share the adapter's inbox repository but use a non-hex prefix
// which cannot be interpreted as a publication under any anchor.
const (
	cancelPrefix = "e-cancel-"
	cancelDomain = "enbu.next.cancel.5"
	cancelLimit  = 64 << 10
)

type cancellation struct {
	_       struct{} `cbor:",toarray"`
	Genesis ID
	Scope   Scope
	Author  *wire.DeviceCard
	Name    string
	Proof   ID
	Stream  ID
	Count   uint64
}

func commitment(opening ID) [16]byte {
	digest := hash(opening[:])
	return [16]byte(digest[:16])
}

func cancelKey(b []byte) string { return objectKey(cancelPrefix, hash(b)) }

// The ticket is signed, encrypted for the owner and designated recovery
// devices, and durably replaces the upload intent BEFORE any remote PUT.
// Retrying a lost response reuses the exact same encrypted bytes.
func (c *Client) cancellation(u *transfer, count uint64) ([]byte, error) {
	if commitment(u.Proof) != u.Stream.Salt {
		return nil, ErrInvalid
	}
	t := &cancellation{Genesis: c.Genesis(), Scope: u.Scope, Author: c.card,
		Name: u.Name, Proof: u.Proof, Stream: u.Stream.ID, Count: count}
	return c.sealCancellation(t)
}
func (c *Client) sealCancellation(t *cancellation) ([]byte, error) {
	raw, err := c.sign(cancelDomain, t, cancelLimit)
	if err != nil {
		return nil, err
	}
	defer clear(raw)
	keys := c.cancelAudience()
	if !slices.Contains(keys, c.card.Recipient) {
		keys = append(keys, c.card.Recipient)
	}
	enc, err := envelope.EncryptForPublicKeys(raw, keys)
	if len(enc) > cancelLimit {
		return nil, ErrLimit
	}
	return enc, err
}

// A ticket confers no general deletion authority. Even a former member
// can only surrender a stream in its own namespace, with its private
// opening. Knowledge of the published descriptor is insufficient.
func (c *Client) openCancellation(data []byte) (*cancellation, error) {
	if len(data) > cancelLimit {
		return nil, ErrInvalid
	}
	raw, err := envelope.Decrypt(data, c.keys.Identity)
	if err != nil {
		return nil, errors.Join(ErrDenied, err)
	}
	defer clear(raw)
	var s signed
	if artifact.DecodeBounded(raw, &s, cancelLimit) != nil {
		return nil, ErrInvalid
	}
	defer clear(s.Body)
	var t cancellation
	if artifact.DecodeBounded(s.Body, &t, cancelLimit) != nil || t.Genesis != c.Genesis() ||
		t.Count == 0 || t.Count > partCount(^uint64(0))+1 || !validFile(t.Name) ||
		t.Proof == (ID{}) || c.pinned.Scopes[t.Scope] == (ID{}) {
		return nil, ErrInvalid
	}
	id, err := cardID(t.Author)
	if err != nil || signing.Verify(t.Author.Key, cancelDomain, s.Body, s.Sig) != nil ||
		t.Stream != streamID(t.Scope, id, t.Name, commitment(t.Proof)) {
		return nil, ErrDenied
	}
	return &t, nil
}

func (c *Client) checkCancellation(ctx context.Context, t *cancellation) error {
	// Check both the last sealed state (including undo history) and
	// changes since then. Never act on an incomplete inbox.
	base := prefix(t.Scope, t.Stream)
	keep, err := c.protected(ctx, t.Scope)
	if err != nil {
		return err
	}
	if keep[base] {
		return ErrConflict
	}
	v, err := c.fileView(ctx, t.Scope, t.Name)
	if err != nil {
		return err
	}
	defer v.close()
	// A withheld change can still refer to this stream.
	if v.pending > 0 {
		return ErrIncomplete
	}
	for _, x := range v.live {
		for _, k := range chunks(t.Scope, x.Value) {
			if rangeBase(k) == base {
				return ErrConflict
			}
		}
	}
	for _, k := range v.retired {
		if rangeBase(k) == base {
			return ErrConflict
		}
	}
	refs := map[string]bool{}
	v.retainHistory(refs)
	if refs[base] {
		return ErrConflict
	}
	return nil
}

func (c *Client) readCancellation(ctx context.Context, name string) (*cancellation, error) {
	if len(name) != len(cancelPrefix)+64 || !strings.HasPrefix(name, cancelPrefix) {
		return nil, ErrInvalid
	}
	raw, err := c.remote.Get(ctx, name)
	if err != nil {
		return nil, err
	}
	if name != cancelKey(raw) {
		return nil, ErrInvalid
	}
	t, err := c.openCancellation(raw)
	if err != nil {
		return nil, err
	}
	if err = c.checkCancellation(ctx, t); err != nil {
		return nil, err
	}
	return t, nil
}

// A long absence can overflow the store's prefix listing limit. Split
// only over the hex digest; a partial result is never a complete queue.
func (c *Client) cancellationNames(ctx context.Context, p string) ([]string, error) {
	names, err := c.remote.List(ctx, p)
	if !errors.Is(err, ErrLimit) || len(p) >= len(cancelPrefix)+64 {
		return names, err
	}
	var all []string
	for _, digit := range "0123456789abcdef" {
		group, e := c.cancellationNames(ctx, p+string(digit))
		if e != nil {
			return nil, e
		}
		all = append(all, group...)
	}
	if len(all) == 0 {
		return nil, ErrIncomplete
	}
	return all, nil
}
