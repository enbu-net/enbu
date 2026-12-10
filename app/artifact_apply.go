package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/fsutil"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/local"
)

const artifactOutboxMarker = "commit"

type ArtifactInput struct {
	ID       artifact.ID
	Observed []artifact.Version
	Metadata artifact.Metadata
	Source   io.Reader
}

type ArtifactApplyResult struct {
	Outbox string `json:"outbox"`
	Commit string `json:"commit"`
}

// ArtifactApply prepares an atomic change and stores all encrypted dependencies
// before the first remote write. A nil Source writes a tombstone.
func (a *App) ArtifactApply(ctx context.Context, where ArtifactLocation, inputs []ArtifactInput) (result ArtifactApplyResult, err error) {
	defer apperr.NormalizeInto(&err)
	result, err = a.ArtifactQueue(ctx, where, inputs)
	if err != nil {
		return result, err
	}
	sent, err := a.ArtifactRetry(ctx, where, result.Outbox)
	if err != nil {
		return result, err
	}
	return sent, nil
}

// ArtifactQueue freezes an edit and stores its signed and encrypted objects
// on this device. Publishing is a separate retryable operation.
func (a *App) ArtifactQueue(ctx context.Context, where ArtifactLocation, inputs []ArtifactInput) (result ArtifactApplyResult, err error) {
	defer apperr.NormalizeInto(&err)
	s, err := a.artifactSession(ctx, where)
	if err != nil {
		return ArtifactApplyResult{}, err
	}
	defer s.close()
	if err := s.savePin(); err != nil {
		return ArtifactApplyResult{}, err
	}
	if len(inputs) == 0 || len(inputs) > 4096 {
		return ArtifactApplyResult{}, artifact.ErrInvalid
	}
	var token artifact.ID
	rand.Read(token[:])
	result = ArtifactApplyResult{Outbox: hex.EncodeToString(token[:])}
	dir := s.spool(result.Outbox)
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
	if err := fsutil.WriteFileAtomic(filepath.Join(dir, artifactOutboxMarker), []byte(result.Commit), 0o600); err != nil {
		return result, err
	}
	return result, nil
}

func stageInputs(ctx context.Context, w *artifact.Workspace, s storage.Store, inputs []ArtifactInput) ([]artifact.Change, error) {
	edits := make([]artifact.Change, 0, len(inputs))
	for i := range inputs {
		in := &inputs[i]
		observed := append([]artifact.Version{}, in.Observed...)
		edit := artifact.Change{Artifact: in.ID, Observed: observed}
		if in.Source != nil {
			m, err := w.Stage(ctx, s, in.Source)
			if err != nil {
				return nil, err
			}
			metadata, err := artifactInputMetadata(w, in)
			if err != nil {
				return nil, err
			}
			edit.Value = &artifact.Artifact{Metadata: metadata, Material: m}
		}
		edits = append(edits, edit)
	}
	slices.SortFunc(edits, func(a, b artifact.Change) int { return slices.Compare(a.Artifact[:], b.Artifact[:]) })
	return edits, nil
}

// ArtifactRetry uses the same staged ciphertext and signed Commit after an
// interrupted upload or unknown result.
func (a *App) ArtifactRetry(ctx context.Context, where ArtifactLocation, token string) (result ArtifactApplyResult, err error) {
	defer apperr.NormalizeInto(&err)
	raw, err := hex.DecodeString(token)
	if err != nil || len(raw) != 16 || hex.EncodeToString(raw) != token {
		return ArtifactApplyResult{}, artifact.ErrInvalid
	}
	s, err := a.artifactSession(ctx, where)
	if err != nil {
		return ArtifactApplyResult{}, err
	}
	defer s.close()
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
	if !slices.Contains(s.pin.Accepted, id) {
		if err := s.SendStaged(ctx, local.New(dir), id, s.device.Signer.Public()); err != nil {
			return err
		}
		s.pin.Accepted = append(s.pin.Accepted, id)
		if err := s.savePin(); err != nil {
			return err
		}
	}
	return os.Remove(filepath.Join(dir, artifactOutboxMarker))
}

// ArtifactExport streams a selected version. Callers writing to a file must
// install its staged bytes only once this operation returns successfully.
func (a *App) ArtifactExport(ctx context.Context, where ArtifactLocation, version artifact.Version, dst io.Writer) (err error) {
	defer apperr.NormalizeInto(&err)
	s, err := a.artifactSession(ctx, where)
	if err != nil {
		return err
	}
	defer s.close()
	if err := s.Read(ctx, version, dst); err != nil {
		return err
	}
	return s.savePin()
}

func artifactInputMetadata(w *artifact.Workspace, in *ArtifactInput) (artifact.Metadata, error) {
	meta := in.Metadata
	if len(in.Observed) == 0 {
		return meta, nil
	}
	base, ok := w.MetadataAt(in.Observed[0])
	if !ok {
		return meta, artifact.ErrDependency
	}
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
	return base, nil
}

func (a *App) ArtifactExportHistory(ctx context.Context, where ArtifactLocation, version artifact.Version, dst io.Writer) (err error) {
	defer apperr.NormalizeInto(&err)
	s, err := a.artifactSession(ctx, where)
	if err != nil {
		return err
	}
	defer s.close()
	device, err := artifact.DeviceAddress(s.device.Signer.Public())
	if err != nil {
		return err
	}
	return s.HistoricalExport(ctx, device, s.device.Identity, version, dst)
}
