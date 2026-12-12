package app

import (
	"context"
	"encoding/hex"
	"errors"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/repository"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/local"
)

type ArtifactRecoveryPreview struct {
	Commit  string                   `json:"commit"`
	Changes []ArtifactRecoveryChange `json:"changes"`
}

type ArtifactRecoveryChange struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Path        string `json:"path"`
	Size        uint64 `json:"size"`
	Deleted     bool   `json:"deleted"`
	Conflict    bool   `json:"conflict"`
	MissingBase bool   `json:"missingBase"`
}

func (a *App) PreviewArtifactRecoveryCommit(ctx context.Context, l ArtifactLocation, commit string) (result ArtifactRecoveryPreview, err error) {
	defer apperr.NormalizeInto(&err)
	var id artifact.Digest
	if err := parseArtifactSelection(commit, id[:]); err != nil {
		return ArtifactRecoveryPreview{}, err
	}
	return a.PreviewArtifactRecovery(ctx, l, id)
}

// PreviewArtifactRecovery verifies one whole recovery candidate. It never
// advances the accepted pin or consumes an outbox entry.
func (a *App) PreviewArtifactRecovery(ctx context.Context, l ArtifactLocation, old artifact.Digest) (result ArtifactRecoveryPreview, err error) {
	defer apperr.NormalizeInto(&err)
	s, err := a.openArtifactSession(ctx, l, true)
	if err != nil {
		return result, err
	}
	defer s.close()
	attempt, err := s.recoveryAttempt(old)
	if err != nil {
		return result, err
	}
	device, err := repository.DeviceAddress(s.device.Signer.Public())
	if err != nil {
		return result, err
	}
	source := attempt.source
	dir := s.recoveryArchive(source)
	if attempt.prepared != (artifact.Digest{}) {
		source = attempt.prepared
		dir = s.spool(attempt.token)
	}
	edits, err := s.PreviewRecovery(ctx, local.New(dir), device, s.device.Identity, source)
	if errors.Is(err, storage.ErrNotFound) && attempt.prepared == (artifact.Digest{}) && s.localRecovery[source] == "" {
		// A newly discovered late edit has no local archive until acceptance.
		edits, err = s.PreviewRecovery(ctx, s.repo.Store, device, s.device.Identity, source)
	}
	if err != nil {
		return result, err
	}
	paths := make(map[artifact.ID]string, len(s.files))
	for i := range s.files {
		paths[s.files[i].ID] = s.files[i].Path
	}
	result.Commit = hex.EncodeToString(old[:])
	result.Changes = make([]ArtifactRecoveryChange, len(edits))
	for i, e := range edits {
		result.Changes[i] = ArtifactRecoveryChange{
			ID: hex.EncodeToString(e.ID[:]), Name: e.Name, Path: paths[e.ID],
			Size: e.Size, Deleted: e.Deleted, Conflict: e.Conflict, MissingBase: e.MissingBase,
		}
	}
	return result, nil
}
