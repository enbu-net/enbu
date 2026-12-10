package app

import (
	"context"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"slices"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/fsutil"
	"github.com/enbu-net/enbu/pkg/storage/local"
)

// ArtifactRecover republishes a reviewed old-epoch Commit with its original
// observed versions. It retains its archived ciphertext and uses an outbox
// slot derived from the old Commit so retries keep an identical new ID.
func (a *App) ArtifactRecover(ctx context.Context, where ArtifactLocation, old artifact.Digest) (result ArtifactApplyResult, err error) {
	defer apperr.NormalizeInto(&err)
	s, err := a.artifactSession(ctx, where)
	if err != nil {
		return ArtifactApplyResult{}, err
	}
	defer s.close()
	if !slices.Contains(s.pin.Recovery, old) {
		return ArtifactApplyResult{}, artifact.ErrDependency
	}
	token := sha512.Sum384(append([]byte("enbu.recover"), old[:]...))
	result = ArtifactApplyResult{Outbox: hex.EncodeToString(token[:16])}
	dir := s.spool(result.Outbox)
	newID, err := readOutboxID(dir)
	if errors.Is(err, os.ErrNotExist) {
		newID, err = s.stageRecovery(ctx, dir, old)
	}
	if err != nil {
		return result, err
	}
	result.Commit = hex.EncodeToString(newID[:])
	if !slices.Contains(s.pin.Accepted, newID) {
		if err := s.SendStaged(ctx, local.New(dir), newID, s.device.Signer.Public()); err != nil {
			return result, err
		}
		s.pin.Accepted = append(s.pin.Accepted, newID)
	}
	s.pin.Recovery = slices.DeleteFunc(s.pin.Recovery, func(d artifact.Digest) bool { return d == old })
	if err := s.savePin(); err != nil {
		return result, err
	}
	return result, os.Remove(filepath.Join(dir, artifactOutboxMarker))
}

func (s *artifactSession) stageRecovery(ctx context.Context, dir string, old artifact.Digest) (artifact.Digest, error) {
	device, err := artifact.DeviceAddress(s.device.Signer.Public())
	if err != nil {
		return artifact.Digest{}, err
	}
	stage := local.New(dir)
	archive := local.New(filepath.Join(s.directory, "recovery"))
	edits, err := s.RecoveryChanges(ctx, archive, stage, device, s.device.Identity, old)
	if err != nil {
		return artifact.Digest{}, err
	}
	id, err := s.StageEdit(ctx, stage, s.device.Signer, edits)
	if err != nil {
		return artifact.Digest{}, err
	}
	return id, fsutil.WriteFileAtomic(filepath.Join(dir, artifactOutboxMarker), []byte(hex.EncodeToString(id[:])), 0o600)
}
