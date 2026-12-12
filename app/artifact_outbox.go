package app

import (
	"context"
	"encoding/hex"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/repository"
	"github.com/enbu-net/enbu/pkg/fsutil"
	"github.com/enbu-net/enbu/pkg/storage/local"
)

func (s *artifactSession) outboxItems(ctx context.Context) ([]string, error) {
	lock, err := s.lockState(ctx)
	if err != nil {
		return nil, err
	}
	defer lock.Close()
	names := make([]string, 0)
	dir, err := s.root.Open(artifactOutboxDir)
	if errors.Is(err, os.ErrNotExist) {
		return names, nil
	}
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	for {
		entries, err := dir.ReadDir(128)
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}
		for _, entry := range entries {
			name := entry.Name()
			if !entry.IsDir() {
				continue
			}
			if draftName(name) {
				s.cleanDraft(name)
				continue
			}
			if !validOutboxToken(name) {
				continue
			}
			if _, err := s.root.Stat(filepath.Join(artifactOutboxDir, name, artifactOutboxMarker)); err == nil {
				names = append(names, name)
			} else if !errors.Is(err, os.ErrNotExist) {
				return nil, err
			} else if err := s.root.RemoveAll(filepath.Join(artifactOutboxDir, name)); err != nil {
				return nil, err
			}
		}
		if errors.Is(err, io.EOF) {
			break
		}
	}
	slices.Sort(names)
	return names, nil
}

// An unpublished edit that crosses a cut stays in its original spool. It
// becomes an explicit recovery choice, not a permanently failing flush item.
func (s *artifactSession) inspectOutbox(ctx context.Context, preview bool) error {
	tokens, err := s.outboxItems(ctx)
	if err != nil {
		return err
	}
	s.acknowledged = make(map[string]artifact.Digest)
	s.queued = make([]string, 0, len(tokens))
	s.localRecovery = map[artifact.Digest]string{}
	for _, token := range tokens {
		if err := s.inspectStaged(ctx, token, preview); err != nil {
			return err
		}
	}
	if len(s.acknowledged) > 0 {
		return s.savePin(ctx, slices.Sorted(maps.Keys(s.acknowledged))...)
	}
	return nil
}

func (s *artifactSession) releaseSent(token string) error {
	if err := s.root.RemoveAll(filepath.Join(artifactOutboxDir, token)); err != nil {
		return err
	}
	for id, old := range s.localRecovery {
		if s.Imported(id) {
			if err := s.root.RemoveAll(filepath.Join(artifactOutboxDir, old)); err != nil {
				return err
			}
		}
	}
	return nil
}

func validOutboxToken(token string) bool {
	raw, err := hex.DecodeString(token)
	return err == nil && len(raw) == 16 && hex.EncodeToString(raw) == token
}

const localEnvelope = "envelope"

func (s *artifactSession) markOutbox(dir string, id artifact.Digest) error {
	sealed, err := s.LocalEdit()
	if err != nil {
		return err
	}
	if err := fsutil.WriteFileAtomic(filepath.Join(dir, localEnvelope), sealed, 0600); err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(filepath.Join(dir, artifactOutboxMarker), []byte(hex.EncodeToString(id[:])), 0600)
}

func (a *App) ArtifactExportLocal(ctx context.Context, l ArtifactLocation, token string, item artifact.ID, dst io.Writer) (err error) {
	defer apperr.NormalizeInto(&err)
	if !validOutboxToken(token) {
		return artifact.ErrInvalid
	}
	s, err := a.localArtifactSession(ctx, l)
	if err != nil {
		return err
	}
	defer s.close()
	dir := s.spool(token)
	id, err := readOutboxID(dir)
	if err != nil {
		return err
	}
	f, err := s.root.Open(filepath.Join(artifactOutboxDir, token, localEnvelope))
	if err != nil {
		return err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, 1<<20+1))
	if err != nil {
		return err
	}
	return repository.ExportLocal(ctx, local.New(dir), raw, artifact.Version{Commit: id, Artifact: item}, s.device.Signer.Public(), s.device.Identity, dst)
}

func (s *artifactSession) inspectStaged(ctx context.Context, token string, preview bool) error {
	dir := s.spool(token)
	id, err := readOutboxID(dir)
	if err != nil {
		return err
	}
	if replacement, ok := s.ImportedCommit(id); ok {
		if !preview {
			if err := s.recordFiles(ctx, replacement, token); err != nil {
				return err
			}
			s.acknowledged[token] = replacement
		}
		return nil
	}
	if !s.AcceptedCommit(id) {
		stale, err := s.StagedOutsideEpoch(ctx, local.New(dir), id)
		if err != nil {
			return err
		}
		if stale {
			s.localRecovery[id] = token
			if !slices.Contains(s.pin.Recovery, id) {
				s.pin.Recovery = append(s.pin.Recovery, id)
			}
			return nil
		}
	}
	s.queued = append(s.queued, token)
	return nil
}
