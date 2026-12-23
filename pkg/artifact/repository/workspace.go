package repository

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/storage"
)

// Workspace is the verified, accepted view of one scope.
type Workspace struct {
	repo     *Repository
	controls *Controls
	epoch    *Epoch
	register *artifact.Register
	values   map[artifact.Version]*artifact.Artifact
	sources  map[artifact.Version]*Epoch
	current  map[artifact.Digest]bool
	late     []artifact.Digest
	preview  bool
	verified map[artifact.Digest]bool
	loadBase func(artifact.Version) (*Base, error)

	incompleteReplay bool
}

type ArtifactState struct {
	ID         artifact.ID
	Candidates []artifact.Candidate
}

func (w *Workspace) Query() []ArtifactState {
	ids := w.register.IDs()
	out := make([]ArtifactState, 0, len(ids))
	for _, id := range ids {
		entry := ArtifactState{ID: id}
		for _, version := range w.register.Heads(id) {
			entry.Candidates = append(entry.Candidates, artifact.Candidate{Version: version, Value: cloneArtifact(w.values[version])})
		}
		out = append(out, entry)
	}
	return out
}

func cloneArtifact(v *artifact.Artifact) *artifact.Artifact {
	if v == nil {
		return nil
	}
	cloned := *v
	cloned.Metadata.Annotations = maps.Clone(v.Metadata.Annotations)
	cloned.Metadata.Tags = slices.Clone(v.Metadata.Tags)
	if v.Material.Inline != nil {
		b := slices.Clone(*v.Material.Inline)
		cloned.Material.Inline = &b
	}
	if v.Material.Blob != nil {
		b := *v.Material.Blob
		cloned.Material.Blob = &b
	}
	return &cloned
}

// Read writes an exact verified candidate into a private staging destination.
func (w *Workspace) Read(ctx context.Context, v artifact.Version, dst io.Writer) error {
	if w.preview {
		return artifact.ErrDependency
	}
	if !w.register.Live(v) || w.values[v] == nil {
		return storage.ErrNotFound
	}
	return w.readMaterial(ctx, w.values[v].Material, dst)
}

func (w *Workspace) readMaterial(ctx context.Context, m artifact.Material, dst io.Writer) error {
	return w.epoch.writeMaterial(ctx, w.repo.Store, m, dst)
}

func (e *Epoch) writeMaterial(ctx context.Context, s storage.Store, m artifact.Material, dst io.Writer) error {
	if m.Blob != nil {
		return e.LoadBlob(ctx, s, m.Blob, dst)
	}
	_, err := io.Copy(dst, bytes.NewReader(*m.Inline))
	return err
}

func (w *Workspace) verifiedHeader(ctx context.Context, s storage.Store, id artifact.Digest) ([]byte, *Commit, error) {
	wire, err := s.FetchHead(ctx, storage.ArtifactCommit, address(id))
	if err != nil {
		return nil, nil, err
	}
	header, err := verifyCommit(wire, id, w.epoch.Workspace, w.epoch.Scope, w.controls.commitWriter)
	if err != nil {
		return nil, nil, err
	}
	return wire, header, nil
}

func (w *Workspace) loadCommit(ctx context.Context, id artifact.Digest, check verification) (*artifact.Changes, error) {
	_, c, err := w.verifiedHeader(ctx, w.repo.Store, id)
	if err != nil {
		return nil, err
	}
	if c.Keys != w.epoch.Keys {
		// Only a device that may still write can have an earlier Commit
		// recovered. A removed device keeps the old Control and epoch key,
		// so without this it could publish after its removal and have its
		// edit offered for recovery and republished by a member.
		if head := w.controls.Head; head != nil {
			if _, err := head.Writer(c.Scope, c.Author); err != nil {
				return nil, fmt.Errorf("%w: %w", errFormerWriter, err)
			}
		}
		return nil, errOldEpoch
	}
	return w.epoch.readChanges(ctx, w.repo.Store, c, check)
}

var (
	errOldEpoch = errors.New("commit from earlier epoch")
	// errFormerWriter marks an earlier-epoch Commit whose author may no
	// longer write. It also matches artifact.ErrAuthority.
	errFormerWriter = errors.New("commit from a device that may no longer write")
)

func (w *Workspace) OutsideCut() []artifact.Digest { return slices.Clone(w.late) }

func (w *Workspace) loadBaseline(ctx context.Context, id artifact.Digest) error {
	next, candidates, err := w.readBaseline(ctx, id, w.register, verification{metadataOnly: w.preview})
	if err != nil {
		return err
	}
	w.register = next
	for i := range candidates {
		w.values[candidates[i].Version] = candidates[i].Value
	}
	return nil
}

// MetadataAt returns metadata from the edit's exact retained base version.
func (w *Workspace) MetadataAt(v artifact.Version) (artifact.Metadata, bool) {
	value := cloneArtifact(w.values[v])
	if value == nil {
		return artifact.Metadata{}, false
	}
	return value.Metadata, true
}

// Confirmed returns the assignment actually accepted for a working copy.
// A different successor may already be live when the reply arrives.
func (w *Workspace) Confirmed(v artifact.Version) (artifact.Metadata, artifact.MaterialIdentity, bool) {
	value := w.values[v]
	if value == nil || w.preview {
		return artifact.Metadata{}, artifact.MaterialIdentity{}, false
	}
	return value.Metadata, value.Material.Identity(), true
}

func (w *Workspace) readBaseline(ctx context.Context, id artifact.Digest, pinned *artifact.Register, check verification) (*artifact.Register, []artifact.Candidate, error) {
	c, err := w.readCheckpoint(ctx, w.epoch, id)
	if err != nil {
		return nil, nil, err
	}
	next, candidates, _, err := w.epoch.readCut(ctx, w.repo.Store, c, pinned, check)
	return next, candidates, err
}
