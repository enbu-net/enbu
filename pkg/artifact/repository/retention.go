package repository

import (
	"context"
	"errors"
	"slices"

	agefile "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/policy"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/opencontainers/go-digest"
)

type RetiredObject struct {
	_    struct{} `cbor:",toarray"`
	Kind storage.Kind
	ID   artifact.Digest
}

func (o RetiredObject) valid() bool {
	switch o.Kind {
	case storage.ArtifactCommit, storage.ArtifactChanges, storage.ArtifactManifest, storage.ArtifactChunk:
		return o.ID != (artifact.Digest{})
	default:
		return false
	}
}

// PreparePrune activates a fresh baseline and signs the exact old object IDs
// seen through accepted Commits in accessible epochs. No deletion happens here.
func (w *Workspace) PreparePrune(ctx context.Context, admin signing.Signer, identity agefile.Identity) (artifact.Digest, error) {
	if !storage.CanDelete(w.repo.Store) {
		return artifact.Digest{}, storage.ErrUnsupported
	}
	if err := w.canPrune(admin.Public()); err != nil {
		return artifact.Digest{}, err
	}
	record := objectSet{}
	device, err := authorID(admin.Public())
	if err != nil {
		return artifact.Digest{}, err
	}
	if err := w.inventory(ctx, record, device, identity); err != nil {
		return artifact.Digest{}, err
	}
	next, err := w.nextControl()
	if err != nil {
		return artifact.Digest{}, err
	}
	ids := record.sorted()
	return w.rotate(ctx, admin, identity, next, ids)
}

// PruneAt resumes exactly the confirmed immutable plan. A subsequent Control
// may have changed both membership and epoch. Recheck authority now, and
// exclude every object required by the current baseline or its successors.
// The count is successful Delete acknowledgments on this invocation. A
// reported missing target is already complete and does not add to it. A
// backend may acknowledge an idempotent delete even for an absent object.
func (w *Workspace) PruneAt(ctx context.Context, admin signing.PublicKey, identity agefile.Identity, confirmed artifact.Digest) (int, error) {
	jobs, err := w.pruneJobs(ctx, admin, identity, confirmed)
	if err != nil {
		return 0, err
	}
	count := 0
	for _, job := range jobs {
		err := w.repo.Store.Delete(ctx, job.Kind, address(job.ID))
		if errors.Is(err, storage.ErrNotFound) {
			continue
		}
		if err != nil {
			return count, err
		}
		count++
	}
	return count, nil
}

// PrunePending verifies the confirmed plan and reports whether any of its
// targets may still exist, with ordinary read access. It must not grant
// deletion authority: the caller opens the workspace again and verifies the
// plan after acquiring consent.
//
// A listing that lacks a target does not prove the target is gone: a stale or
// partial listing would end the prune with objects left behind. A target the
// listing shows is pending; every other one is looked up by its address
// (storage.Present), and only a backend that reports it absent counts as
// deleted. Any other failure is returned, so an unknown state never reads as
// complete.
func (w *Workspace) PrunePending(ctx context.Context, admin signing.PublicKey, identity agefile.Identity, confirmed artifact.Digest) (bool, error) {
	jobs, err := w.pruneJobs(ctx, admin, identity, confirmed)
	if err != nil || len(jobs) == 0 {
		return false, err
	}
	store := storage.Operation(w.repo.Store)
	listed, err := listedTargets(ctx, store, jobs)
	if err != nil || listed {
		return listed, err
	}
	for _, job := range jobs {
		present, err := storage.Present(ctx, store, job.Kind, address(job.ID))
		if err != nil || present {
			return present, err
		}
	}
	return false, nil
}

// listedTargets reports whether a fresh listing shows any job: a cheap
// positive answer. A negative one proves nothing on its own.
func listedTargets(ctx context.Context, store storage.Store, jobs []RetiredObject) (bool, error) {
	pending := make(map[storage.Kind]map[digest.Digest]bool)
	for _, job := range jobs {
		if pending[job.Kind] == nil {
			pending[job.Kind] = make(map[digest.Digest]bool)
		}
		pending[job.Kind][address(job.ID)] = true
	}
	for _, kind := range []storage.Kind{storage.ArtifactCommit, storage.ArtifactChanges, storage.ArtifactManifest, storage.ArtifactChunk} {
		expected := pending[kind]
		if len(expected) == 0 {
			continue
		}
		revs, err := store.Discover(ctx, kind)
		if err != nil {
			return false, err
		}
		for _, rev := range revs {
			if expected[rev] {
				return true, nil
			}
		}
	}
	return false, nil
}

func (w *Workspace) pruneJobs(ctx context.Context, admin signing.PublicKey, identity agefile.Identity, confirmed artifact.Digest) ([]RetiredObject, error) {
	if err := w.canPrune(admin); err != nil {
		return nil, err
	}
	plan := w.controls.records[confirmed]
	if plan == nil {
		return nil, artifact.ErrAuthority
	}
	space := plan.control.space(w.epoch.Scope)
	if space == nil || space.Checkpoint == nil {
		return nil, artifact.ErrAuthority
	}
	epoch := w.epoch
	if space.Keys != epoch.Keys {
		id, err := authorID(admin)
		if err != nil {
			return nil, err
		}
		epoch, err = w.historicalEpoch(ctx, id, space.Keys, identity)
		if err != nil {
			return nil, err
		}
	}
	jobs, err := w.retirement(ctx, epoch, *space.Checkpoint)
	if err != nil {
		return nil, err
	}
	// Verify the full signed inventory. Graph stores can delete only tagged roots.
	if storage.ArtifactGraph(w.repo.Store) {
		jobs = slices.DeleteFunc(jobs, func(job RetiredObject) bool { return !job.Kind.ArtifactRoot() })
	}
	return jobs, nil
}

func (w *Workspace) readCheckpoint(ctx context.Context, epoch *Epoch, ref artifact.Digest) (*Checkpoint, error) {
	origin, err := w.controls.epochOrigin(epoch.Scope, epoch.Keys)
	if err != nil {
		return nil, err
	}
	raw, err := w.repo.Store.FetchHead(ctx, storage.ArtifactCheckpoint, address(ref))
	if err != nil {
		return nil, err
	}
	manager, err := origin.Writer(epoch.Scope, origin.control.Author)
	if err != nil {
		return nil, err
	}
	return origin.VerifyCut(epoch.Scope, raw, ref, manager)
}

func (w *Workspace) retirement(ctx context.Context, epoch *Epoch, ref artifact.Digest) ([]RetiredObject, error) {
	c, err := w.readCheckpoint(ctx, epoch, ref)
	if err != nil {
		return nil, err
	}
	out, err := w.readRetirement(ctx, epoch, c)
	if err != nil {
		return nil, err
	}
	if len(out) > 0 {
		if err := w.verifyRetirement(ctx, out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// readRetirement returns the plan a cut signs, whose author was allowed to
// retire objects. It does not check the plan against the current register.
func (w *Workspace) readRetirement(ctx context.Context, epoch *Epoch, c *Checkpoint) ([]RetiredObject, error) {
	if c.Retirement == nil {
		return nil, nil
	}
	out, err := readPages[RetiredObject](ctx, epoch, w.repo.Store, storage.ArtifactRetirement, *c.Retirement)
	if err != nil {
		return nil, err
	}
	for _, entry := range out {
		if !entry.valid() {
			return nil, artifact.ErrInvalid
		}
	}
	if len(out) > 0 && !w.mayRetire(c) {
		return nil, artifact.ErrAuthority
	}
	return out, nil
}

func (w *Workspace) mayRetire(c *Checkpoint) bool {
	if len(c.Parents) != 1 {
		return false
	}
	parent := w.controls.records[c.Parents[0]]
	return parent != nil && parent.decision.Allowed(deviceName(c.Author), policy.HistoryCompact, policy.Target{Env: scopeName(c.Scope)})
}

func (w *Workspace) canPrune(key signing.PublicKey) error {
	id, err := authorID(key)
	if err != nil {
		return err
	}
	v := w.controls.Head
	if _, err := v.Writer(w.epoch.Scope, id); err != nil {
		return err
	}
	if !v.decision.Allowed(deviceName(id), policy.HistoryCompact, policy.Target{Env: scopeName(w.epoch.Scope)}) {
		return artifact.ErrAuthority
	}
	return nil
}

func (w *Workspace) verifyRetirement(ctx context.Context, jobs []RetiredObject) error {
	live := objectSet{}
	space := w.controls.Head.control.space(w.epoch.Scope)
	if space == nil || space.Checkpoint == nil {
		return artifact.ErrAuthority
	}
	if _, _, err := w.readBaseline(ctx, *space.Checkpoint, new(artifact.Register), verification{objects: live}); err != nil {
		return err
	}
	for id := range w.current {
		live.add(storage.ArtifactCommit, id)
		if _, err := w.loadCommit(ctx, id, verification{objects: live}); err != nil {
			return err
		}
	}
	for _, job := range jobs {
		// Deleting a Commit is safe only while its receipts keep the edits
		// based on it verifiable. One without receipts was never accepted
		// here: it may be waiting for recovery on some device.
		if live[job] || job.Kind == storage.ArtifactCommit && !w.register.Applied(job.ID) {
			return artifact.ErrInvalid
		}
	}
	return nil
}
