package app

import (
	"context"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"

	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/repository"
	"github.com/enbu-net/enbu/pkg/fsutil"
	"github.com/enbu-net/enbu/pkg/identity"
	"github.com/fxamacker/cbor/v2"
)

func basePath(v artifact.Version) string {
	return filepath.Join("bases", hex.EncodeToString(v.Artifact[:])+"-"+hex.EncodeToString(v.Commit[:]))
}

func (s *artifactSession) keepBase(ctx context.Context, f *ArtifactFile) error {
	if len(f.Base) != 1 {
		return nil
	}
	v := artifact.Version{Artifact: f.ID, Commit: f.Base[0]}
	if slices.Contains(s.pin.Bases, v) {
		return nil
	}
	b, available, err := s.CaptureBase(ctx, v)
	if err != nil || !available {
		return err
	}
	raw, err := cbor.Marshal(b)
	if err != nil {
		return err
	}
	defer clear(raw)
	cipher, err := age.EncryptForPublicKeys(raw, []string{s.device.Identity.Recipient().String()})
	if err != nil {
		return err
	}
	if err := s.root.MkdirAll("bases", 0700); err != nil {
		return err
	}
	if err := fsutil.WriteFileAtomic(filepath.Join(s.directory, basePath(v)), cipher, 0600); err != nil {
		return err
	}
	s.pin.Bases = append(s.pin.Bases, v)
	return nil
}

func (p *artifactPin) readBase(dir string, dev *identity.Device, v artifact.Version) (*repository.Base, error) {
	if !slices.Contains(p.Bases, v) {
		return nil, artifact.ErrConflict
	}
	f, err := os.Open(filepath.Join(dir, basePath(v)))
	if errors.Is(err, os.ErrNotExist) {
		return nil, artifact.ErrConflict
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	cipher, err := io.ReadAll(io.LimitReader(f, 3<<20))
	if err != nil {
		return nil, err
	}
	raw, err := age.Decrypt(cipher, dev.Identity)
	if err != nil {
		return nil, err
	}
	defer clear(raw)
	var base repository.Base
	if err := cbor.Unmarshal(raw, &base); err != nil {
		return nil, err
	}
	return &base, nil
}

// Forget a base in the atomic pin before unlinking its encrypted file.
// A crash between these steps leaves an orphan, never a broken reference.
func (s *artifactSession) releasedBases() []artifact.Version {
	if s.Workspace == nil || len(s.queued) > 0 || len(s.pin.Recovery) > 0 {
		return nil
	}
	keep := map[artifact.Version]bool{}
	for _, files := range s.copies {
		for i := range files {
			for _, id := range files[i].Base {
				keep[artifact.Version{Artifact: files[i].ID, Commit: id}] = true
			}
		}
	}
	var released []artifact.Version
	s.pin.Bases = slices.DeleteFunc(s.pin.Bases, func(v artifact.Version) bool {
		if keep[v] || s.NeededBase(v) {
			return false
		}
		released = append(released, v)
		return true
	})
	return released
}
