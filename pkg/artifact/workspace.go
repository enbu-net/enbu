package artifact

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha512"
	"errors"
	"io"
	"maps"
	"slices"

	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/storage"
)

// Workspace is the verified, accepted view of one scope.
type Workspace struct {
	repo     *Repository
	controls *Controls
	epoch    *Epoch
	register *Register
	values   map[Version]*Artifact
	current  map[Digest]bool
}

type ArtifactState struct {
	ID         ID
	Candidates []Candidate
}

func (w *Workspace) Query() []ArtifactState {
	ids := slices.SortedFunc(maps.Keys(w.register.live), func(a, b ID) int {
		return slices.Compare(a[:], b[:])
	})
	out := make([]ArtifactState, 0, len(ids))
	for _, id := range ids {
		entry := ArtifactState{ID: id}
		for _, version := range w.register.Heads(id) {
			entry.Candidates = append(entry.Candidates, Candidate{Version: version, Value: cloneArtifact(w.values[version])})
		}
		out = append(out, entry)
	}
	return out
}

func cloneArtifact(v *Artifact) *Artifact {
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
func (w *Workspace) Read(ctx context.Context, v Version, dst io.Writer) error {
	if !w.register.live[v.Artifact][v.Commit] || w.values[v] == nil {
		return storage.ErrNotFound
	}
	return w.readMaterial(ctx, w.values[v].Material, dst)
}

func (w *Workspace) readMaterial(ctx context.Context, m Material, dst io.Writer) error {
	if m.Blob != nil {
		return w.epoch.LoadBlob(ctx, w.repo.Store, m.Blob, dst)
	}
	_, err := io.Copy(dst, bytes.NewReader(*m.Inline))
	return err
}

// PrepareEdit uses the explicit observed versions supplied by a preview.
// Persist and publish its immutable bytes before advancing the local base.
func (w *Workspace) PrepareEdit(ctx context.Context, signer signing.Signer, edits []Change) (*Publication, error) {
	author, err := authorID(signer.Public())
	if err != nil {
		return nil, err
	}
	if _, err := w.controls.Head.Writer(w.epoch.Scope, author); err != nil {
		return nil, err
	}
	for i := range edits {
		for _, v := range edits[i].Observed {
			if !w.register.known[v] {
				return nil, ErrDependency
			}
		}
	}
	changes := Changes{Kind: changesKind, Edits: edits}
	rand.Read(changes.Nonce[:])
	return w.epoch.Prepare(ctx, w.repo.Store, w.controls.Head.id, signer, &changes)
}

// StageMaterial uploads a fresh representation in the current epoch. The
// staged material becomes discoverable through a later published Commit.
func (w *Workspace) StageMaterial(ctx context.Context, src io.Reader) (Material, error) {
	sample := make([]byte, MaxInlineBytes+1)
	n, err := io.ReadFull(src, sample)
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		data := sample[:n]
		return Material{Inline: &data}, nil
	}
	if err != nil {
		return Material{}, err
	}
	ref, err := w.epoch.StoreBlob(ctx, w.repo.Store, io.MultiReader(bytes.NewReader(sample), src))
	if err != nil {
		return Material{}, err
	}
	return Material{Blob: ref}, nil
}

func (w *Workspace) commitHeader(ctx context.Context, id Digest) (*Commit, error) {
	_, header, err := w.readCommitHeader(ctx, id)
	return header, err
}

func (w *Workspace) readCommitHeader(ctx context.Context, id Digest) ([]byte, *Commit, error) {
	frame, err := w.repo.Store.FetchHead(ctx, storage.ArtifactCommit, "", address(id))
	if err != nil {
		return nil, nil, err
	}
	var envelope signed
	var commit Commit
	if sha512.Sum384(frame) != id || decodeFrame(frame, &envelope) != nil || decodeFrame(envelope.Body, &commit) != nil {
		return nil, nil, ErrInvalid
	}
	return frame, &commit, nil
}

func (w *Workspace) readCommit(ctx context.Context, id Digest) (*Changes, error) {
	frame, commit, err := w.readCommitHeader(ctx, id)
	if err != nil {
		return nil, err
	}
	if commit.Workspace != w.epoch.Workspace || commit.Scope != w.epoch.Scope || commit.Keys != w.epoch.Keys {
		return nil, ErrAuthority
	}
	control := w.controls.records[commit.Control]
	if control == nil {
		return nil, ErrAuthority
	}
	scope := control.control.space(commit.Scope)
	if scope == nil || scope.Keys != commit.Keys {
		return nil, ErrAuthority
	}
	key, err := control.Writer(commit.Scope, commit.Author)
	if err != nil {
		return nil, err
	}
	if _, err := VerifyCommit(frame, id, commit.Workspace, commit.Scope, key); err != nil {
		return nil, err
	}
	var changes Changes
	if err := w.epoch.get(ctx, w.repo.Store, storage.ArtifactChanges, commit.Payload, &changes); err != nil {
		return nil, err
	}
	if err := changes.validate(); err != nil {
		return nil, err
	}
	if err := w.epoch.checkBlobs(ctx, w.repo.Store, &changes); err != nil {
		return nil, err
	}
	return &changes, nil
}

// OpenWorkspace loads the active baseline and replays valid Commits in causal
// order. Pending commits are returned explicitly for retry on a stale listing.
func (r *Repository) OpenWorkspace(ctx context.Context, controls *Controls, epoch *Epoch) (*Workspace, []Digest, error) {
	return r.OpenWorkspacePinned(ctx, controls, epoch, nil)
}

// OpenWorkspacePinned includes known IDs despite a stale backend listing.
func (r *Repository) OpenWorkspacePinned(ctx context.Context, controls *Controls, epoch *Epoch, pinned []Digest) (*Workspace, []Digest, error) {
	space := controls.Head.control.space(epoch.Scope)
	if space == nil || space.Keys != epoch.Keys || controls.Head.Workspace() != epoch.Workspace {
		return nil, nil, ErrAuthority
	}
	w := &Workspace{repo: r, controls: controls, epoch: epoch, register: new(Register), values: map[Version]*Artifact{}, current: map[Digest]bool{}}
	if space.Checkpoint != nil {
		if err := w.loadBaseline(ctx, *space.Checkpoint); err != nil {
			return nil, nil, err
		}
	}
	ids, err := r.Store.Discover(ctx, storage.ArtifactCommit, "")
	if err != nil {
		return nil, nil, err
	}
	for _, id := range pinned {
		ids = append(ids, address(id))
	}
	queue := make(map[Digest]*Changes)
	seen := map[Digest]bool{}
	var pending []Digest
	for _, ref := range ids {
		id, err := fromAddress(ref)
		if err != nil {
			return nil, nil, err
		}
		if w.register.applied[id] || seen[id] {
			continue
		}
		seen[id] = true
		changes, err := w.readCommit(ctx, id)
		switch {
		case errors.Is(err, ErrAuthority), errors.Is(err, ErrInvalid), errors.Is(err, signing.ErrInvalidSignature):
		case errors.Is(err, storage.ErrNotFound):
			pending = append(pending, id)
		case err != nil:
			return nil, nil, err
		default:
			queue[id] = changes
		}
	}
	pending = append(pending, w.applyQueue(queue)...)
	slices.SortFunc(pending, compareDigest)
	return w, pending, nil
}

func (w *Workspace) applyQueue(queue map[Digest]*Changes) []Digest {
	for {
		prior := len(queue)
		for id, c := range queue {
			if err := w.register.ApplyVerified(id, c); err != nil {
				continue
			}
			for i := range c.Edits {
				e := &c.Edits[i]
				w.values[Version{Commit: id, Artifact: e.Artifact}] = e.Value
			}
			w.current[id] = true
			delete(queue, id)
		}
		if len(queue) == prior {
			return slices.SortedFunc(maps.Keys(queue), compareDigest)
		}
	}
}

func (w *Workspace) loadBaseline(ctx context.Context, id Digest) error {
	origin, err := w.controls.keyOrigin(w.epoch.Scope, w.epoch.Keys)
	if err != nil {
		return err
	}
	frame, err := w.repo.Store.FetchHead(ctx, storage.ArtifactCheckpoint, "", address(id))
	if err != nil {
		return err
	}
	_, manager, err := w.controls.keyPlan(origin, w.epoch.Scope)
	if err != nil {
		return err
	}
	c, err := origin.VerifyCut(w.epoch.Scope, frame, id, manager)
	if err != nil {
		return err
	}
	next, candidates, _, err := w.epoch.ReadCut(ctx, w.repo.Store, c, w.register)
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
func (w *Workspace) MetadataAt(v Version) (Metadata, bool) {
	value := cloneArtifact(w.values[v])
	if value == nil {
		return Metadata{}, false
	}
	return value.Metadata, true
}
