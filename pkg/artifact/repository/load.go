package repository

import (
	"context"
	"errors"
	"io"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/opencontainers/go-digest"
)

// OpenWorkspace loads the active baseline and replays valid Commits in causal
// order. Pending commits are returned explicitly for retry on a stale listing.
func (r *Repository) OpenWorkspace(ctx context.Context, controls *Controls, epoch *Epoch) (*Workspace, []artifact.Digest, error) {
	return r.OpenWorkspacePinned(ctx, controls, epoch, nil)
}

// OpenWorkspacePinned includes known IDs despite a stale backend listing.
func (r *Repository) OpenWorkspacePinned(ctx context.Context, controls *Controls, epoch *Epoch, pinned []artifact.Digest) (*Workspace, []artifact.Digest, error) {
	return r.Load(ctx, controls, epoch, LoadOptions{Include: pinned})
}

// LoadOptions separates metadata previews from durable acceptance. Verified
// names complete immutable Commits previously checked on this device.
type LoadOptions struct {
	LoadBase func(artifact.Version) (*Base, error)
	Replica  []byte
	Include  []artifact.Digest
	Verified []artifact.Proof
	Preview  bool
}

func (r *Repository) Load(ctx context.Context, controls *Controls, epoch *Epoch, opts LoadOptions) (*Workspace, []artifact.Digest, error) {
	space := controls.Head.control.space(epoch.Scope)
	if space == nil || space.Keys != epoch.Keys || controls.Head.Workspace() != epoch.Workspace {
		return nil, nil, artifact.ErrAuthority
	}
	w := &Workspace{repo: r, controls: controls, epoch: epoch, register: new(artifact.Register), values: map[artifact.Version]*artifact.Artifact{}, current: map[artifact.Digest]bool{}}
	w.preview = opts.Preview
	w.loadBase = opts.LoadBase
	w.verified = make(map[artifact.Digest]bool, len(opts.Verified))
	for _, p := range opts.Verified {
		w.verified[p.Commit] = true
	}
	if w.restoreReplica(opts.Replica, opts.Verified) {
		w.indexReplicaBlobs()
	} else if space.Checkpoint != nil {
		if err := w.loadBaseline(ctx, *space.Checkpoint); err != nil {
			return nil, nil, err
		}
	}
	ids, err := r.Store.Discover(ctx, storage.ArtifactCommit)
	if err != nil {
		return nil, nil, err
	}
	for id := range w.verified {
		ids = append(ids, address(id))
	}
	for _, id := range opts.Include {
		ids = append(ids, address(id))
	}
	return w.replayCommits(ctx, ids)
}

// Graph stores locate a blob through the Commit that published it. Baseline
// layers are already indexed by opening the Controls, even after pruning.
func (w *Workspace) indexReplicaBlobs() {
	index, ok := w.repo.Store.(interface {
		IndexArtifactManifest(manifest, commit digest.Digest)
	})
	if !ok || w.preview {
		return
	}
	for v, value := range w.values {
		if w.current[v.Commit] && value != nil && value.Material.Blob != nil {
			index.IndexArtifactManifest(address(value.Material.Blob.Manifest), address(v.Commit))
		}
	}
}

func (w *Workspace) replayCommits(ctx context.Context, ids []digest.Digest) (*Workspace, []artifact.Digest, error) {
	queue := make(map[artifact.Digest]*artifact.Changes)
	seen := map[artifact.Digest]bool{}
	var pending []artifact.Digest
	for _, ref := range ids {
		id, err := fromAddress(ref)
		if err != nil {
			return nil, nil, err
		}
		if w.register.Applied(id) || seen[id] {
			continue
		}
		seen[id] = true
		changes, err := w.loadCommit(ctx, id, verification{metadataOnly: w.preview || w.verified[id]})
		switch {
		case ctx.Err() != nil:
			return nil, nil, ctx.Err()
		case errors.Is(err, errOldEpoch), errors.Is(err, errFormerWriter) && w.verified[id]:
			// This device accepted a Commit by a device removed since, before
			// the removal reached it: keep it outside the cut, where it goes
			// to this device's recovery, rather than fail every load.
			w.late = append(w.late, id)
		case invalidRecord(err):
			if w.verified[id] {
				return nil, nil, err
			}
			// Replay also excludes descendants, independent of listing order.
			queue[id] = nil
		case unavailableCommit(err):
			pending = append(pending, id)
		case err != nil:
			return nil, nil, err
		default:
			queue[id] = changes
		}
	}
	if err := w.register.ReplayWithin(queue, MaxReceipts, w.verified); err != nil {
		return nil, nil, err
	}
	for id, c := range queue {
		if !w.register.Applied(id) {
			pending = append(pending, id)
			continue
		}
		for i := range c.Edits {
			e := &c.Edits[i]
			w.values[artifact.Version{Commit: id, Artifact: e.Artifact}] = e.Value
		}
		w.current[id] = true
	}
	w.incompleteReplay = len(pending) != 0
	slices.SortFunc(pending, artifact.CompareDigest)
	return w, pending, nil
}

// A storage read failure is not evidence that a Commit is invalid. Let
// integrity and read-limit failures abort replay rather than discarding work.
func invalidRecord(err error) bool {
	return errors.Is(err, artifact.ErrAuthority) || errors.Is(err, artifact.ErrInvalid) ||
		errors.Is(err, signing.ErrInvalidSignature)
}

func unavailableCommit(err error) bool {
	var timeout interface{ Timeout() bool }
	var temporary interface{ Temporary() bool }
	return errors.Is(err, storage.ErrNotFound) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) ||
		errors.Is(err, context.DeadlineExceeded) || errors.As(err, &timeout) && timeout.Timeout() ||
		errors.As(err, &temporary) && temporary.Temporary()
}
