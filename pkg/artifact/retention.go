package artifact

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"

	agefile "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/policy"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/opencontainers/go-digest"
)

type RetiredObject struct {
	_    struct{} `cbor:",toarray"`
	Kind storage.Kind
	ID   Digest
}

func (o RetiredObject) valid() bool {
	switch o.Kind {
	case storage.ArtifactCommit, storage.ArtifactChanges, storage.ArtifactManifest, storage.ArtifactChunk:
		return o.ID != (Digest{})
	default:
		return false
	}
}

func (i InventoryEntry) valid() bool {
	if i.Retired != nil {
		return i.Version == nil && i.Observed != nil && len(i.Observed) == 0 && i.Retired.valid()
	}
	return i.Version != nil && i.Observed != nil
}

type retirementStore struct {
	storage.Store
	read map[RetiredObject]bool
}

func (s retirementStore) FetchHead(ctx context.Context, k storage.Kind, scope string, ref digest.Digest) ([]byte, error) {
	wire, err := s.Store.FetchHead(ctx, k, scope, ref)
	if err != nil {
		return nil, err
	}
	id, err := fromAddress(ref)
	if err != nil {
		return nil, err
	}
	o := RetiredObject{Kind: k, ID: id}
	if o.valid() {
		s.read[o] = true
	}
	return wire, nil
}

// PreparePrune activates a fresh baseline and signs the exact old object IDs
// seen through the current epoch's accepted Commits. No deletion happens here.
func (w *Workspace) PreparePrune(ctx context.Context, admin signing.Signer, identity agefile.Identity) (Digest, error) {
	if !storage.CanDelete(w.repo.Store) {
		return Digest{}, storage.ErrUnsupported
	}
	if err := w.canPrune(admin.Public()); err != nil {
		return Digest{}, err
	}
	record := retirementStore{Store: w.repo.Store, read: map[RetiredObject]bool{}}
	view := w.withStore(record)
	for commit := range w.current {
		if _, err := view.readCommit(ctx, commit); err != nil {
			return Digest{}, err
		}
	}
	next, err := w.nextControl()
	if err != nil {
		return Digest{}, err
	}
	ids := slices.SortedFunc(maps.Keys(record.read), func(a, b RetiredObject) int {
		if order := cmp.Compare(a.Kind, b.Kind); order != 0 {
			return order
		}
		return compareDigest(a.ID, b.ID)
	})
	return w.rotate(ctx, admin, identity, next, ids)
}

// Prune applies the inventory authorized by the active checkpoint. A partial
// backend failure can be retried against the same signed inventory.
func (w *Workspace) Prune(ctx context.Context, admin signing.PublicKey) (int, error) {
	if err := w.canPrune(admin); err != nil {
		return 0, err
	}
	jobs, err := w.activeRetirement(ctx)
	if err != nil {
		return 0, err
	}
	count := 0
	for _, job := range jobs {
		if err := w.repo.Store.Delete(ctx, job.Kind, "", address(job.ID)); err != nil && !errors.Is(err, storage.ErrNotFound) {
			return count, err
		}
		count++
	}
	return count, nil
}

func (w *Workspace) activeRetirement(ctx context.Context) ([]RetiredObject, error) {
	space := w.controls.Head.control.space(w.epoch.Scope)
	if space == nil || space.Checkpoint == nil {
		return nil, ErrAuthority
	}
	origin, err := w.controls.keyOrigin(w.epoch.Scope, w.epoch.Keys)
	if err != nil {
		return nil, err
	}
	ref := *space.Checkpoint
	raw, err := w.repo.Store.FetchHead(ctx, storage.ArtifactCheckpoint, "", address(ref))
	if err != nil {
		return nil, err
	}
	_, manager, err := w.controls.keyPlan(origin, w.epoch.Scope)
	if err != nil {
		return nil, err
	}
	c, err := origin.VerifyCut(w.epoch.Scope, raw, ref, manager)
	if err != nil {
		return nil, err
	}
	entries, err := readPages[InventoryEntry](ctx, w.epoch, w.repo.Store, storage.ArtifactInventory, c.Inventory)
	if err != nil {
		return nil, err
	}
	var out []RetiredObject
	for _, e := range entries {
		if !e.valid() {
			return nil, ErrInvalid
		}
		if e.Retired != nil {
			out = append(out, *e.Retired)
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
		return ErrAuthority
	}
	return nil
}

func (w *Workspace) verifyRetirement(ctx context.Context, c *Checkpoint, jobs []RetiredObject) error {
	parent := w.controls.records[c.Parents[0]]
	target := policy.Target{Env: scopeName(c.Scope)}
	if len(c.Parents) != 1 || parent == nil || !parent.decision.Allowed(deviceName(c.Author), policy.HistoryCompact, target) {
		return ErrAuthority
	}
	live := retirementStore{Store: w.repo.Store, read: map[RetiredObject]bool{}}
	view := w.withStore(live)
	candidates, err := readPages[Candidate](ctx, w.epoch, live, storage.ArtifactBaseline, c.Baseline)
	if err != nil {
		return err
	}
	if err := w.epoch.verifyCandidates(ctx, live, candidates); err != nil {
		return err
	}
	for id := range w.current {
		if _, err := view.readCommit(ctx, id); err != nil {
			return err
		}
	}
	for _, job := range jobs {
		if live.read[job] {
			return ErrInvalid
		}
	}
	return nil
}
