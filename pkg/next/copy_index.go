package next

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
)

const (
	copyIndexDomain = "enbu.next.copy-index.5"
	copyIndexName   = "copies"
	copySlots       = 64
)

// Only encrypted, signed local records link a path to a shared name.
// Entries are ordered by last successful save, oldest first.
type copyRef struct {
	_       struct{} `cbor:",toarray"`
	Key     ID
	Path    ID
	Version ID
	Name    string
	Slot    uint8
}
type copyIndex []*copyRef

func (r *copyRef) filename() string { return fmt.Sprintf("copy-%02x", r.Slot) }

func (c *Client) copyIndex() (copyIndex, error) {
	var refs copyIndex
	err := c.readLocal(copyIndexName, copyIndexDomain, &refs)
	if errors.Is(err, ErrAbsent) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var used [copySlots]bool
	for _, r := range refs {
		if r == nil || r.Slot >= copySlots || used[r.Slot] {
			return nil, ErrInvalid
		}
		used[r.Slot] = true
	}
	return refs, nil
}

func (refs copyIndex) allocate(r *copyRef) copyIndex {
	idx := slices.IndexFunc(refs, func(old *copyRef) bool { return old.Key == r.Key })
	if idx < 0 && len(refs) == copySlots {
		idx = 0
	}
	if idx >= 0 {
		r.Slot = refs[idx].Slot
		refs = slices.Delete(refs, idx, idx+1)
	} else {
		var used [copySlots]bool
		for _, old := range refs {
			used[old.Slot] = true
		}
		for used[r.Slot] {
			r.Slot++
		}
	}
	return append(refs, r)
}

func (c *Client) readCopy(ref *copyRef) (*copyBase, error) {
	var b copyBase
	if err := c.readLocal(ref.filename(), copyDomain, &b); err != nil {
		return nil, err
	}
	// Never trust a receipt left by an interrupted index update.
	if b.Key != ref.Key || b.Version != ref.Version {
		clear(b.Text)
		return nil, ErrAbsent
	}
	return &b, nil
}

func (c *Client) origin(key ID) (*copyBase, error) {
	refs, err := c.copyIndex()
	if err != nil {
		return nil, err
	}
	for _, r := range refs {
		if r.Key == key {
			return c.readCopy(r)
		}
	}
	return nil, ErrAbsent
}

// CopyTarget suggests a shared name for a native picker. The caller must
// display this target and obtain confirmation with a fresh observation.
func (c *Client) CopyTarget(s Scope, path string) (string, error) {
	refs, err := c.copyIndex()
	if err != nil {
		return "", err
	}
	key := c.copyKey(s, "", path)
	for _, r := range slices.Backward(refs) {
		if r.Path != key {
			continue
		}
		if r.Key != c.copyKey(s, r.Name, path) {
			return "", ErrInvalid
		}
		b, err := c.readCopy(r)
		if errors.Is(err, ErrAbsent) {
			return "", nil
		}
		if err != nil {
			return "", err
		}
		clear(b.Text)
		return r.Name, nil
	}
	return "", nil
}

func (w *capture) remember(c *Client, s Scope, name, path string, id ID, diverged bool) error {
	id = c.moved(id)
	refs, err := c.copyIndex()
	if err != nil {
		return err
	}
	r := &copyRef{Key: c.copyKey(s, name, path), Path: c.copyKey(s, "", path), Name: name, Version: id}
	refs = refs.allocate(r)
	b := &copyBase{Key: r.Key, Version: id, Diverged: diverged}
	if !w.large && previewText(w.b) {
		b.Text = append([]byte{}, w.b...)
		defer clear(b.Text)
	}
	if err := c.writeLocal(r.filename(), copyDomain, b); err != nil {
		return err
	}
	return c.writeLocal(copyIndexName, copyIndexDomain, refs)
}

// A reviewed merge does not modify the user's file. Keep the exact local
// input as the baseline for the next local delta, and require comparison
// even against an unchanged shared version when its bytes differ.
func (c *Client) uploadReviewed(ctx context.Context, s Scope, e Edit, path string, src io.Reader, review ID) (ID, bool, error) {
	var w capture
	defer func() { clear(w.b) }()
	p, err := c.Compare(ctx, s, e, path, io.TeeReader(src, &w))
	if err != nil {
		return ID{}, false, err
	}
	defer clear(p.Text)
	if p.Review != review {
		return ID{}, false, ErrConflict
	}
	e.Data = p.Text
	id, err := c.Share(ctx, s, []Edit{e})
	if err != nil {
		return id, false, err
	}
	return id, w.remember(c, s, e.Name, path, id, !bytes.Equal(w.b, p.Text)) == nil, nil
}
