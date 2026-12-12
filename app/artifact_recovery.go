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
	attempt, err := s.recoveryAttempt(old)
	if err != nil {
		return result, err
	}
	result.Outbox = attempt.token
	id := attempt.prepared
	if id == (artifact.Digest{}) {
		id, err = s.stageRecovery(ctx, attempt.token, attempt.source)
		if err != nil {
			return result, err
		}
	}
	result.Commit = hex.EncodeToString(id[:])
	return result, s.sendArtifact(ctx, attempt.token, id)
}

type recoveryAttempt struct {
	source   artifact.Digest
	token    string
	prepared artifact.Digest
}

// Traverse displaced attempts identically in preview and publication. The
// first absent marker denotes the next attempt, which only publication creates.
func (s *artifactSession) recoveryAttempt(old artifact.Digest) (recoveryAttempt, error) {
	if !slices.Contains(s.pin.Recovery, old) {
		return recoveryAttempt{}, artifact.ErrDependency
	}
	for range len(s.localRecovery) + 1 {
		key := sha512.Sum384(append([]byte("enbu.recover"), old[:]...))
		token := hex.EncodeToString(key[:16])
		id, err := readOutboxID(s.spool(token))
		if errors.Is(err, os.ErrNotExist) {
			return recoveryAttempt{source: old, token: token}, nil
		}
		if err != nil {
			return recoveryAttempt{}, err
		}
		if s.localRecovery[id] != token || s.Imported(id) {
			return recoveryAttempt{source: old, token: token, prepared: id}, nil
		}
		old = id
	}
	return recoveryAttempt{}, artifact.ErrDependency
}

func (s *artifactSession) recoveryArchive(id artifact.Digest) string {
	if token, ok := s.localRecovery[id]; ok {
		return s.spool(token)
	}
	return filepath.Join(s.directory, "recovery")
}

func (s *artifactSession) stageRecovery(ctx context.Context, target string, old artifact.Digest) (artifact.Digest, error) {
	draft, err := s.newDraft(ctx)
	if err != nil {
		return artifact.Digest{}, err
	}
	defer draft.discard()
	dir := draft.dir
	stage := local.New(dir)
	archive := local.New(s.recoveryArchive(old))
	id, err := s.StageRecovery(ctx, archive, stage, s.device.Signer, s.device.Identity, old)
	if err != nil {
		return artifact.Digest{}, err
	}
	if token, localSource := s.localRecovery[old]; localSource {
		if err := s.inheritIntent(s.spool(token), dir); err != nil {
			return artifact.Digest{}, err
		}
	}
	return id, s.commitDraft(ctx, draft, target, id)
}
