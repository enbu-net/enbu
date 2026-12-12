package app

import (
	"context"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/repository"
	"github.com/enbu-net/enbu/pkg/storage"
)

// ArtifactPush resumes an interrupted publication first. A retry never folds
// an edit made after staging into the old signed Commit.
func (a *App) ArtifactPush(ctx context.Context, where ArtifactLocation) (result ArtifactApplyResult, err error) {
	defer apperr.NormalizeInto(&err)
	s, err := a.artifactSession(ctx, where)
	if err != nil {
		return ArtifactApplyResult{}, err
	}
	defer s.close()
	if len(s.queued) > 0 {
		for _, token := range s.queued {
			id, err := readOutboxID(s.spool(token))
			if err != nil {
				return result, err
			}
			result = ArtifactApplyResult{Outbox: token, Commit: hex.EncodeToString(id[:])}
			if err := s.sendArtifact(ctx, token, id); err != nil {
				return result, err
			}
		}
		return result, nil
	}
	for id := range s.localRecovery {
		if !s.Imported(id) {
			return result, artifact.ErrDependency
		}
	}
	err = a.withFolder(func(root *os.Root) error {
		var queueErr error
		result, queueErr = s.queueFiles(ctx, root)
		return queueErr
	})
	if err != nil || result.Outbox == "" {
		return result, err
	}
	return s.publishQueued(ctx, result)
}

func (s *artifactSession) publishQueued(ctx context.Context, result ArtifactApplyResult) (ArtifactApplyResult, error) {
	id, err := readOutboxID(s.spool(result.Outbox))
	if err != nil {
		return result, err
	}
	return result, s.sendArtifact(ctx, result.Outbox, id)
}

func (s *artifactSession) queueFiles(ctx context.Context, root *os.Root) (ArtifactApplyResult, error) {
	inputs := make([]ArtifactInput, 0, len(s.files))
	for i := range s.files {
		if err := ctx.Err(); err != nil {
			return ArtifactApplyResult{}, err
		}
		f := &s.files[i]
		digest, err := artifactFileDigest(root, f.Path)
		if errors.Is(err, os.ErrNotExist) && len(f.Base) > 0 {
			continue
		}
		if err != nil {
			return ArtifactApplyResult{}, err
		}
		if digest == f.Digest {
			continue
		}
		in := f.input()
		in.Metadata, in.root, in.path, in.complete, in.expected = f.Metadata, root, f.Path, true, digest
		inputs = append(inputs, in)
	}
	if len(inputs) == 0 {
		return ArtifactApplyResult{}, nil
	}
	return s.queue(ctx, inputs)
}

func (in *ArtifactInput) stage(ctx context.Context, w *repository.Workspace, store storage.Store) (*artifact.Artifact, error) {
	metadata, err := artifactInputMetadata(w, in)
	if err != nil {
		return nil, err
	}
	source := in.Source
	if in.root != nil {
		if err := checkWritablePath(in.root, in.path); err != nil {
			return nil, err
		}
		file, err := in.root.Open(filepath.FromSlash(in.path))
		if err != nil {
			return nil, err
		}
		defer file.Close()
		source = file
	}
	m, err := w.Stage(ctx, store, source)
	if err != nil {
		return nil, err
	}
	sum := m.Identity().Digest
	if in.expected != "" && hex.EncodeToString(sum[:]) != in.expected {
		return nil, artifact.ErrConflict
	}
	return &artifact.Artifact{Metadata: metadata, Material: m}, nil
}

func (f *ArtifactFile) input() ArtifactInput {
	in := ArtifactInput{ID: f.ID}
	for _, id := range f.Base {
		in.Observed = append(in.Observed, artifact.Version{Artifact: f.ID, Commit: id})
	}
	return in
}
