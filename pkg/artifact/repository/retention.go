package repository

import (
	"context"
	"errors"

	agefile "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/policy"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/storage"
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

// Prune applies the inventory authorized by the active checkpoint. A partial
// backend failure can be retried against the same signed inventory.
func (w *Workspace) Prune(ctx context.Context, admin signing.PublicKey) (int, error) {
	return w.PruneAt(ctx, admin, nil, w.ControlID())
}

// PruneAt resumes exactly the confirmed immutable plan. A subsequent Control
// may have changed both membership and epoch. Recheck authority now, and
// exclude every object required by the current baseline or its successors.
// The count is successful Delete acknowledgments on this invocation. A
// reported missing target is already complete and does not add to it. A
// backend may acknowledge an idempotent delete even for an absent object.
func (w *Workspace) PruneAt(ctx context.Context, admin signing.PublicKey, identity agefile.Identity, confirmed artifact.Digest) (int, error) {
	if err := w.canPrune(admin); err != nil {
		return 0, err
	}
	plan := w.controls.records[confirmed]
	if plan == nil {
		return 0, artifact.ErrAuthority
	}
	space := plan.control.space(w.epoch.Scope)
	if space == nil || space.Checkpoint == nil {
		return 0, artifact.ErrAuthority
	}
	epoch := w.epoch
	if space.Keys != epoch.Keys {
		id, err := authorID(admin)
		if err != nil {
			return 0, err
		}
		epoch, err = w.historicalEpoch(ctx, id, space.Keys, identity)
		if err != nil {
			return 0, err
		}
	}
	jobs, err := w.retirement(ctx, epoch, *space.Checkpoint)
	if err != nil {
		return 0, err
	}
	// Verify the same signed inventory on every backend. Only the
	// transport determines which objects have their own deletion target.
	graph := storage.ArtifactGraph(w.repo.Store)
	count := 0
	for _, job := range jobs {
		if graph && !job.Kind.ArtifactRoot() {
			continue
		}
		err := w.repo.Store.Delete(ctx, job.Kind, "", address(job.ID))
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

func (w *Workspace) readCheckpoint(ctx context.Context, epoch *Epoch, ref artifact.Digest) (*Checkpoint, error) {
	origin, err := w.controls.epochOrigin(epoch.Scope, epoch.Keys)
	if err != nil {
		return nil, err
	}
	raw, err := w.repo.Store.FetchHead(ctx, storage.ArtifactCheckpoint, "", address(ref))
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
	if len(out) > 0 {
		if err := w.verifyRetirement(ctx, c, out); err != nil {
			return nil, err
		}
	}
	return out, nil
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

func (w *Workspace) verifyRetirement(ctx context.Context, c *Checkpoint, jobs []RetiredObject) error {
	parent := w.controls.records[c.Parents[0]]
	target := policy.Target{Env: scopeName(c.Scope)}
	if len(c.Parents) != 1 || parent == nil || !parent.decision.Allowed(deviceName(c.Author), policy.HistoryCompact, target) {
		return artifact.ErrAuthority
	}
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
		if live[job] {
			return artifact.ErrInvalid
		}
	}
	return nil
}
