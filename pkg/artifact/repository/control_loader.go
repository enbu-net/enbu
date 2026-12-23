package repository

import (
	"context"
	"errors"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/storage"
)

// Budget all roots, including a pin and parents absent from the listing.
// Exhaustion must fail the entire open: unlike an invalid branch, a branch
// we didn't finish checking might be the current head.
type controlLoader struct {
	repo        *Repository
	controls    *Controls
	rejected    map[artifact.Digest]error
	readsLeft   int
	edgeBudget  int
	draftBudget int
}

func newControlLoader(r *Repository, state *Controls) *controlLoader {
	return &controlLoader{
		repo: r, controls: state,
		rejected:    make(map[artifact.Digest]error),
		readsLeft:   storage.MaxDiscoveryRefs(storage.ArtifactControl),
		edgeBudget:  1 << 20,  // up to 48 MiB of parent digests held on one path
		draftBudget: 64 << 20, // wire bytes awaiting verification, not the verified index
	}
}

// Parent links are unauthenticated until the Control verifies, so they
// only bound memory on the current path, like drafts. A step over the
// budget keeps its count and rereads links by address when it resumes.
type controlStep struct {
	id      artifact.Digest
	parents []artifact.Digest
	count   int
	next    int
	draft   *controlDraft
	cached  int
}

// load walks the ancestry in post-order. Only the current path is active;
// a later root may share a parent or skip an already unavailable branch.
// A new operation retries absent objects against a fresh listing.
func (l *controlLoader) load(ctx context.Context, id artifact.Digest) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if l.controls.records[id] != nil {
		return nil
	}
	if err := l.rejected[id]; err != nil {
		return err
	}
	if l.reuse(id) {
		return nil
	}
	active := make(map[artifact.Digest]bool)
	path := []controlStep{{id: id}}
	available, edges := l.draftBudget, l.edgeBudget
	for len(path) > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		last := len(path) - 1
		step := &path[last]
		if !active[step.id] {
			if err := l.begin(ctx, step, available, edges); err != nil {
				return l.reject(path, err)
			}
			available -= step.cached
			edges -= len(step.parents)
			active[step.id] = true
		}
		if step.next < step.count {
			parent, unloaded, err := l.nextParent(ctx, step, active)
			if err != nil {
				return l.reject(path, err)
			}
			if unloaded {
				path = append(path, controlStep{id: parent})
			}
			continue
		}
		if err := l.finish(ctx, step); err != nil {
			return l.reject(path, err)
		}
		delete(active, step.id)
		available += step.cached
		edges += len(step.parents)
		path[last] = controlStep{}
		path = path[:last]
	}
	return nil
}

// Cache only candidates that can be skipped. Integrity or resource failures
// from storage do not establish that the addressed Control was invalid.
func skippableControl(err error) bool {
	return errors.Is(err, storage.ErrNotFound) || errors.Is(err, artifact.ErrAuthority) ||
		errors.Is(err, artifact.ErrInvalid) || errors.Is(err, signing.ErrInvalidSignature)
}

func (l *controlLoader) reject(path []controlStep, err error) error {
	if skippableControl(err) {
		for i := range path {
			l.rejected[path[i].id] = err
		}
	}
	return err
}

func (l *controlLoader) read(ctx context.Context, id artifact.Digest) (*controlDraft, error) {
	frame, err := fetchManagement(ctx, l.repo.Store, storage.ArtifactControl, id)
	if err != nil {
		return nil, err
	}
	return parseControl(frame, id)
}

func (l *controlLoader) begin(ctx context.Context, step *controlStep, available, edges int) error {
	draft, err := l.fetch(ctx, step.id)
	if err != nil {
		return err
	}
	step.count = len(draft.body.Parents)
	if step.count <= edges {
		step.parents = draft.body.Parents
	}
	if n := len(draft.envelope.Body) + len(draft.envelope.Signature); n <= available {
		step.draft, step.cached = draft, n
	}
	return nil
}

// Each fetch counts against the operation's read budget, including the
// link rereads of a step whose parents were not kept on the path.
func (l *controlLoader) fetch(ctx context.Context, id artifact.Digest) (*controlDraft, error) {
	if l.readsLeft == 0 {
		return nil, storage.ErrDiscoveryLimit
	}
	l.readsLeft--
	return l.read(ctx, id)
}

// Scan already verified parents together. A transient list is dropped
// before descending, so it never adds to the retained path.
func (l *controlLoader) nextParent(ctx context.Context, step *controlStep, active map[artifact.Digest]bool) (artifact.Digest, bool, error) {
	links, err := l.links(ctx, step)
	if err != nil {
		return artifact.Digest{}, false, err
	}
	for step.next < len(links) {
		if err := ctx.Err(); err != nil {
			return artifact.Digest{}, false, err
		}
		parent := links[step.next]
		step.next++
		if active[parent] {
			return artifact.Digest{}, false, artifact.ErrInvalid
		}
		if err := l.rejected[parent]; err != nil {
			return artifact.Digest{}, false, err
		}
		if l.controls.records[parent] == nil {
			return parent, true, nil
		}
	}
	return artifact.Digest{}, false, nil
}

func (l *controlLoader) links(ctx context.Context, step *controlStep) ([]artifact.Digest, error) {
	switch {
	case step.parents != nil:
		return step.parents, nil
	case step.draft != nil:
		return step.draft.body.Parents, nil
	}
	draft, err := l.fetch(ctx, step.id)
	if err != nil {
		return nil, err
	}
	if len(draft.body.Parents) != step.count {
		return nil, artifact.ErrInvalid
	}
	return draft.body.Parents, nil
}

func (l *controlLoader) finish(ctx context.Context, step *controlStep) error {
	draft := step.draft
	if draft == nil {
		// Deep paths with large rosters retain just the parent links. At
		// most one additional read, checked against the same address, and
		// counted like every other read.
		var err error
		draft, err = l.fetch(ctx, step.id)
		if err != nil {
			return err
		}
	}
	parents := make([]*VerifiedControl, len(draft.body.Parents))
	for i, id := range draft.body.Parents {
		parents[i] = l.controls.records[id]
	}
	v, err := draft.verify(ctx, l.repo.Genesis, parents)
	if err != nil {
		return err
	}
	l.controls.indexVerified(v)
	l.repo.rememberVerified(v)
	return nil
}

// reuse indexes id and its ancestors from what the Repository verified
// before, parents first, as a fresh walk would. It reports false, having
// indexed only complete ancestries, when any of them was not verified yet;
// the walk then reads and verifies the rest.
func (l *controlLoader) reuse(id artifact.Digest) bool {
	type visit struct {
		v    *VerifiedControl
		next int
	}
	root := l.repo.verifiedControl(id)
	if root == nil {
		return false
	}
	path := []visit{{v: root}}
	var reused []artifact.Digest
	// Not fetched, but their manifests may still locate dependencies; the
	// newest first, as a fresh walk would have read them. A partial reuse
	// notes what it indexed too.
	defer func() {
		for _, id := range slices.Backward(reused) {
			storage.NoteArtifactRoot(l.repo.Store, storage.ArtifactControl, address(id))
		}
	}()
	for len(path) > 0 {
		top := &path[len(path)-1]
		parents := top.v.control.Parents
		if top.next < len(parents) {
			parent := parents[top.next]
			top.next++
			if l.controls.records[parent] != nil {
				continue
			}
			p := l.repo.verifiedControl(parent)
			if p == nil {
				return false
			}
			path = append(path, visit{v: p})
			continue
		}
		if l.controls.records[top.v.id] == nil {
			l.controls.indexVerified(top.v)
			reused = append(reused, top.v.id)
		}
		path = path[:len(path)-1]
	}
	return true
}
