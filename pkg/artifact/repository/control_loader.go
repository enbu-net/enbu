package repository

import (
	"context"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/storage"
)

// Budget all roots, including a pin and parents absent from the listing.
// Exhaustion must fail the entire open: unlike an invalid branch, a branch
// we didn't finish checking might be the current head.
type controlLoader struct {
	repo        *Repository
	controls    *Controls
	readsLeft   int
	edgesLeft   int
	draftBudget int
}

func newControlLoader(r *Repository, state *Controls) *controlLoader {
	return &controlLoader{
		repo: r, controls: state,
		readsLeft:   storage.MaxDiscoveryRefs(storage.ArtifactControl),
		edgesLeft:   1 << 20,  // up to 48 MiB of parent digests, even for wide merges
		draftBudget: 64 << 20, // wire bytes awaiting verification, not the verified index
	}
}

type controlStep struct {
	id      artifact.Digest
	parents []artifact.Digest
	next    int
	draft   *controlDraft
	cached  int
}

// load walks the ancestry in post-order. Only the current path is active;
// a later root may share a parent or retry a previously missing dependency.
func (l *controlLoader) load(ctx context.Context, id artifact.Digest) error {
	if l.controls.records[id] != nil {
		return ctx.Err()
	}
	active := make(map[artifact.Digest]bool)
	path := []controlStep{{id: id}}
	available := l.draftBudget
	for len(path) > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		last := len(path) - 1
		step := &path[last]
		if !active[step.id] {
			if err := l.begin(ctx, step, available); err != nil {
				return err
			}
			available -= step.cached
			active[step.id] = true
		}
		if step.next < len(step.parents) {
			parent := step.parents[step.next]
			step.next++
			if active[parent] {
				return artifact.ErrInvalid
			}
			if l.controls.records[parent] == nil {
				path = append(path, controlStep{id: parent})
			}
			continue
		}
		if err := l.finish(ctx, step); err != nil {
			return err
		}
		delete(active, step.id)
		available += step.cached
		path[last] = controlStep{}
		path = path[:last]
	}
	return nil
}

func (l *controlLoader) read(ctx context.Context, id artifact.Digest) (*controlDraft, error) {
	frame, err := fetchManagement(ctx, l.repo.Store, storage.ArtifactControl, id)
	if err != nil {
		return nil, err
	}
	return parseControl(frame, id)
}

func (l *controlLoader) begin(ctx context.Context, step *controlStep, available int) error {
	if l.readsLeft == 0 {
		return storage.ErrDiscoveryLimit
	}
	l.readsLeft--
	draft, err := l.read(ctx, step.id)
	if err != nil {
		return err
	}
	step.parents = draft.body.Parents
	if len(step.parents) > l.edgesLeft {
		return storage.ErrDiscoveryLimit
	}
	l.edgesLeft -= len(step.parents)
	if n := len(draft.envelope.Body) + len(draft.envelope.Signature); n <= available {
		step.draft, step.cached = draft, n
	}
	return nil
}

func (l *controlLoader) finish(ctx context.Context, step *controlStep) error {
	draft := step.draft
	if draft == nil {
		// Deep paths with large rosters retain just the parent links. At
		// most one additional read, checked against the same address.
		var err error
		draft, err = l.read(ctx, step.id)
		if err != nil {
			return err
		}
	}
	parents := make([]*VerifiedControl, len(step.parents))
	for i, id := range step.parents {
		parents[i] = l.controls.records[id]
	}
	v, err := draft.verify(ctx, l.repo.Genesis, parents)
	if err != nil {
		return err
	}
	l.controls.indexVerified(v)
	return nil
}
