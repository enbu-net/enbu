package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"

	"github.com/enbu-net/enbu/pkg/next"
	"github.com/enbu-net/enbu/pkg/next/store"
)

const (
	originalSuffix = ".origin"
	currentSuffix  = ".active"
)

func storeID(url string) string {
	if p, err := parsePlace(url); err == nil {
		url = p.identity()
	}
	sum := sha256.Sum256([]byte("next-5/" + url))
	return hex.EncodeToString(sum[:])
}

// The journal and hardware-backed identity never move. Untrusted address
// strings never become file paths. Both retired and half-switched addresses
// must fail closed, including an attempt to join again with an old invite.
func deviceJournal(base, url string, create bool) (string, *store.Disk, error) {
	root := filepath.Join(base, program)
	book, err := store.OpenDisk(root)
	if err != nil {
		return "", nil, err
	}
	defer func() { _ = book.Close() }()
	id := storeID(url)
	origin, err := resolveAddress(book, id)
	if errors.Is(err, next.ErrAbsent) && create {
		if err = unusedAddress(root, id); err == nil {
			origin = id
			err = book.Write(id+currentSuffix, []byte(id))
		}
	}
	if err != nil {
		return "", nil, errors.Join(errDevice, err)
	}
	path := filepath.Join(root, origin)
	j, err := store.OpenDisk(path)
	return path, j, err
}

func unusedAddress(root, id string) error {
	_, err := os.Lstat(filepath.Join(root, id))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return next.ErrConflict
}

func resolveAddress(book *store.Disk, id string) (string, error) {
	origin := id
	alias, err := book.Read(id + originalSuffix)
	if err == nil {
		origin = string(alias)
		b, e := hex.DecodeString(origin)
		if e != nil || len(b) != sha256.Size || hex.EncodeToString(b) != origin || origin == id {
			return "", next.ErrInvalid
		}
	} else if !errors.Is(err, next.ErrAbsent) {
		return "", err
	}
	active, err := book.Read(origin + currentSuffix)
	if origin != id && errors.Is(err, next.ErrAbsent) {
		return "", next.ErrConflict
	}
	if err != nil {
		return "", err
	}
	if string(active) != id {
		return "", next.ErrConflict
	}
	return origin, nil
}

// The short-lived book lock serializes lookup + journal lock acquisition
// against this commit. The session still holds the original journal lock.
// A crash between writes reserves the target for a retry by this device,
// but only the final atomic replacement selects the new active address.
func commitAddress(ctx context.Context, base, oldURL, newURL string) error {
	root := filepath.Join(base, program)
	book, err := store.OpenDisk(root)
	if err != nil {
		return err
	}
	defer func() { _ = book.Close() }()
	origin, err := resolveAddress(book, storeID(oldURL))
	if err != nil {
		return err
	}
	target := storeID(newURL)
	if err = unusedAddress(root, target); err != nil {
		return err
	}
	if _, err = book.Read(target + currentSuffix); !errors.Is(err, next.ErrAbsent) {
		return next.ErrConflict
	}
	alias, err := book.Read(target + originalSuffix)
	switch {
	case errors.Is(err, next.ErrAbsent):
		if err = book.Write(target+originalSuffix, []byte(origin)); err != nil {
			return err
		}
	case err != nil:
		return err
	case string(alias) != origin:
		return next.ErrConflict
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	return book.Write(origin+currentSuffix, []byte(target))
}

func (s *session) switchStorage(o *operation, r *response) error {
	if !o.Confirm {
		return errConfirm
	}
	old, err := location(s.url)
	if err != nil {
		return err
	}
	target, err := location(o.NewStore)
	if err != nil || old.Scheme != target.Scheme || samePlace(s.url, o.NewStore) {
		return next.ErrInvalid
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	source, dest := *o, *o
	source.Store, dest.Store = s.url, o.NewStore
	a, err := backend(&source)
	if err != nil {
		return err
	}
	b, err := backend(&dest)
	if err != nil {
		return err
	}
	return s.switchVerified(base, o.NewStore, a, b, r)
}

func (s *session) switchVerified(base, newURL string, a, b next.Remote, r *response) error {
	if err := s.c.CheckStorageCopy(s.ctx, a, b); err != nil {
		return err
	}
	pinned := s.c.Pin()
	if err := store.VerifyCopy(s.ctx, a, b); err != nil {
		return err
	}
	if err := s.c.CheckStorageCopy(s.ctx, a, b); err != nil {
		return err
	}
	if s.c.Pin() != pinned {
		return next.ErrConflict
	}
	if err := commitAddress(s.ctx, base, s.url, newURL); err != nil {
		return err
	}
	s.close()
	r.Message = "この端末の保存先を変更しました。新しい保存先で開き直してください。"
	return nil
}
