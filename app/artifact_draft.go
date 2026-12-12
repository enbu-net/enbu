package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/fsutil"
)

const (
	draftPrefix = ".draft-"
	draftLease  = "active.lock"
)

// Drafts may read a long stream or fetch historical keys. Only this draft
// is leased while staging. Other sessions can inspect and update the pin.
type artifactDraft struct {
	dir   string
	lease *fsutil.Lock
}

func draftName(name string) bool {
	token, ok := strings.CutPrefix(name, draftPrefix)
	return ok && validOutboxToken(token)
}

func (s *artifactSession) newDraft(ctx context.Context) (*artifactDraft, error) {
	lock, err := s.lockState(ctx)
	if err != nil {
		return nil, err
	}
	defer lock.Close()
	var nonce artifact.ID
	rand.Read(nonce[:])
	dir := s.spool(draftPrefix + hex.EncodeToString(nonce[:]))
	if err := s.root.MkdirAll(artifactOutboxDir, 0700); err != nil {
		return nil, err
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		return nil, err
	}
	lease, err := fsutil.LockFile(filepath.Join(dir, draftLease), false)
	if err != nil {
		_ = os.Remove(dir)
		return nil, err
	}
	return &artifactDraft{dir: dir, lease: lease}, nil
}

func (d *artifactDraft) discard() {
	if d.lease != nil {
		_ = d.lease.Close()
	}
	_ = os.RemoveAll(d.dir)
}

// A crashed writer leaves an unlocked draft. Never wait for live writers.
func (s *artifactSession) cleanDraft(name string) {
	if s.pin.Management != nil && s.pin.Management.Draft == name {
		return
	}
	dir := s.spool(name)
	lease, err := fsutil.LockExisting(filepath.Join(dir, draftLease), false)
	if err == nil {
		_ = lease.Close()
	} else if !os.IsNotExist(err) {
		return
	}
	_ = s.root.RemoveAll(filepath.Join(artifactOutboxDir, name))
}

func (s *artifactSession) commitDraft(ctx context.Context, d *artifactDraft, token string, id artifact.Digest) error {
	if err := s.markOutbox(d.dir, id); err != nil {
		return err
	}
	lock, err := s.lockState(ctx)
	if err != nil {
		return err
	}
	defer lock.Close()
	err = d.lease.Close()
	d.lease = nil
	if err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(d.dir, draftLease)); err != nil {
		return err
	}
	if err := lock.writePin(); err != nil {
		return err
	}
	return fsutil.Rename(d.dir, s.spool(token))
}
