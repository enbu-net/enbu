package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/repository"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/local"
)

const artifactOutboxMarker = "commit"

type ArtifactInput struct {
	ID       artifact.ID
	Observed []artifact.Version
	Metadata artifact.Metadata
	Source   io.Reader
	complete bool
	resolve  bool
	selected *artifact.Version
	expected string
	root     *os.Root
	path     string
}

type ArtifactApplyResult struct {
	Outbox string `json:"outbox"`
	Commit string `json:"commit"`
}

// ArtifactApply prepares an atomic change and stores all encrypted dependencies
// before the first remote write. A nil Source writes a tombstone.
func (a *App) ArtifactApply(ctx context.Context, where ArtifactLocation, inputs []ArtifactInput) (result ArtifactApplyResult, err error) {
	defer normalizeError(&err)
	ctx = repository.WithManagementReads(ctx)
	result, err = a.ArtifactQueue(ctx, where, inputs)
	if err != nil {
		return result, err
	}
	sent, err := a.artifactRetry(ctx, where, result.Outbox)
	if err != nil {
		return result, err
	}
	return sent, nil
}

// ArtifactQueue freezes an edit and stores its signed and encrypted objects
// on this device. Publishing is a separate retryable operation.
func (a *App) ArtifactQueue(ctx context.Context, where ArtifactLocation, inputs []ArtifactInput) (result ArtifactApplyResult, err error) {
	defer normalizeError(&err)
	s, err := a.artifactSession(ctx, where)
	if err != nil {
		return ArtifactApplyResult{}, err
	}
	defer s.close()
	return s.queue(ctx, inputs)
}

func (s *artifactSession) queue(ctx context.Context, inputs []ArtifactInput) (ArtifactApplyResult, error) {
	if len(inputs) == 0 || len(inputs) > 4096 {
		return ArtifactApplyResult{}, artifact.ErrInvalid
	}
	var token artifact.ID
	rand.Read(token[:])
	result := ArtifactApplyResult{Outbox: hex.EncodeToString(token[:])}
	draft, err := s.newDraft(ctx)
	if err != nil {
		return result, err
	}
	defer draft.discard()
	dir := draft.dir
	staging := local.New(dir)
	edits, err := stageInputs(ctx, s.Workspace, staging, inputs)
	if err != nil {
		return result, err
	}
	id, err := s.StageEdit(ctx, staging, s.device.Signer, edits)
	if err != nil {
		return result, err
	}
	result.Commit = hex.EncodeToString(id[:])
	if err := s.saveIntent(dir, inputs); err != nil {
		return result, err
	}
	if err := s.commitDraft(ctx, draft, result.Outbox, id); err != nil {
		return result, err
	}
	return result, nil
}

func stageInputs(ctx context.Context, w *repository.Workspace, s storage.Store, inputs []ArtifactInput) ([]artifact.Change, error) {
	edits := make([]artifact.Change, 0, len(inputs))
	for i := range inputs {
		in := &inputs[i]
		observed := append([]artifact.Version{}, in.Observed...)
		edit := artifact.Change{Artifact: in.ID, Observed: observed}
		if in.resolve && !w.Reviewed(in.ID, in.Observed) {
			return nil, artifact.ErrConflict
		}
		if in.selected != nil {
			value, err := w.StageCandidate(ctx, s, *in.selected)
			if err != nil {
				return nil, err
			}
			edit.Value = value
		} else if in.Source != nil || in.root != nil {
			value, err := in.stage(ctx, w, s)
			if err != nil {
				return nil, err
			}
			edit.Value = value
		}
		edits = append(edits, edit)
	}
	slices.SortFunc(edits, func(a, b artifact.Change) int { return slices.Compare(a.Artifact[:], b.Artifact[:]) })
	return edits, nil
}

// ArtifactRetry uses the same staged ciphertext and signed Commit after an
// interrupted upload or unknown result.
func (a *App) ArtifactRetry(ctx context.Context, where ArtifactLocation, token string) (result ArtifactApplyResult, err error) {
	defer normalizeError(&err)
	return a.artifactRetry(repository.WithManagementReads(ctx), where, token)
}

func (a *App) artifactRetry(ctx context.Context, where ArtifactLocation, token string) (ArtifactApplyResult, error) {
	if !validOutboxToken(token) {
		return ArtifactApplyResult{}, artifact.ErrInvalid
	}
	s, err := a.artifactSession(ctx, where)
	if err != nil {
		return ArtifactApplyResult{}, err
	}
	defer s.close()
	if id, ok := s.acknowledged[token]; ok {
		return ArtifactApplyResult{Outbox: token, Commit: hex.EncodeToString(id[:])}, nil
	}
	id, err := readOutboxID(s.spool(token))
	if err != nil {
		return ArtifactApplyResult{}, err
	}
	out := ArtifactApplyResult{Outbox: token, Commit: hex.EncodeToString(id[:])}
	err = s.sendArtifact(ctx, out.Outbox, id)
	return out, err
}

func readOutboxID(dir string) (artifact.Digest, error) {
	var id artifact.Digest
	root, err := os.OpenRoot(dir)
	if err != nil {
		return id, err
	}
	defer root.Close()
	f, err := root.Open(artifactOutboxMarker)
	if err != nil {
		return id, err
	}
	var content [97]byte
	n, err := io.ReadFull(f, content[:])
	_ = f.Close()
	if !errors.Is(err, io.ErrUnexpectedEOF) || n != 96 {
		return id, artifact.ErrInvalid
	}
	_, err = hex.Decode(id[:], content[:n])
	return id, err
}

func (s *artifactSession) sendArtifact(ctx context.Context, token string, id artifact.Digest) error {
	dir := s.spool(token)
	if !s.AcceptedCommit(id) && !s.Imported(id) {
		if err := s.SendStaged(ctx, local.New(dir), id, s.device.Signer.Public()); err != nil {
			return err
		}
		if err := s.refresh(ctx, id); err != nil {
			return err
		}
	}
	if s.AcceptedCommit(id) {
		if err := s.recordFiles(ctx, id, token); err != nil {
			return err
		}
	}
	if !s.AcceptedCommit(id) && !s.Imported(id) {
		if err := s.savePin(ctx); err != nil {
			return err
		}
		return artifact.ErrDependency
	}
	return s.savePin(ctx, token)
}

// ArtifactExport streams a selected version. Callers writing to a file must
// install its staged bytes only once this operation returns successfully.
func (a *App) ArtifactExport(ctx context.Context, where ArtifactLocation, version artifact.Version, dst io.Writer) (err error) {
	defer normalizeError(&err)
	s, err := a.artifactSession(ctx, where)
	if err != nil {
		return err
	}
	defer s.close()
	if err := s.Read(ctx, version, dst); err != nil {
		return err
	}
	return s.savePin(ctx)
}

func artifactInputMetadata(w *repository.Workspace, in *ArtifactInput) (artifact.Metadata, error) {
	meta := in.Metadata
	if in.complete {
		return meta, nil
	}
	if len(in.Observed) == 0 {
		return meta, nil
	}
	var chosen *artifact.Metadata
	for _, v := range in.Observed {
		base, ok := w.MetadataAt(v)
		if !ok {
			continue
		}
		candidate := overlayMetadata(base, meta)
		if chosen != nil && !chosen.Equal(&candidate) {
			return meta, artifact.ErrDependency
		}
		chosen = &candidate
	}
	if chosen == nil {
		return meta, artifact.ErrDependency
	}
	return *chosen, nil
}

func overlayMetadata(base, meta artifact.Metadata) artifact.Metadata {
	if meta.Name != "" {
		base.Name = meta.Name
	}
	if meta.Mode != "" {
		base.Mode = meta.Mode
	}
	if meta.MediaType != "" {
		base.MediaType = meta.MediaType
	}
	if meta.Tags != nil {
		base.Tags = meta.Tags
	}
	if meta.Annotations != nil {
		base.Annotations = meta.Annotations
	}
	return base
}

func (a *App) ArtifactExportHistory(ctx context.Context, where ArtifactLocation, version artifact.Version, dst io.Writer) (err error) {
	defer normalizeError(&err)
	s, err := a.artifactSession(ctx, where)
	if err != nil {
		return err
	}
	defer s.close()
	device, err := repository.DeviceAddress(s.device.Signer.Public())
	if err != nil {
		return err
	}
	return s.HistoricalExport(ctx, device, s.device.Identity, version, dst)
}

// ArtifactExportView streams the selected Artifact's unambiguous current
// content without writing a new Commit or resolving unrelated conflicts.
func (a *App) ArtifactExportView(ctx context.Context, where ArtifactLocation, id artifact.ID, dst io.Writer) (err error) {
	defer normalizeError(&err)
	s, err := a.artifactSession(ctx, where)
	if err != nil {
		return err
	}
	defer s.close()
	if _, err := s.ExportView(ctx, id, dst); err != nil {
		return err
	}
	return s.savePin(ctx)
}
