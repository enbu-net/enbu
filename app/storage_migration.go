package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"sort"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/policy"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

// ChangeStorage copies verified ciphertext and history before changing enbu.toml.
// The team must pause writes until every member has the new enbu.toml: immutable
// OCI objects provide no cross-registry lock or atomic redirect for old clients.
func (a *App) ChangeStorage(ctx context.Context, storageURL string) (err error) {
	defer apperr.NormalizeInto(&err)
	if a.StorageURL != "" {
		return apperr.New(apperr.CodeInvalidArgument, "storage migration cannot use a storage override", nil)
	}
	s, err := a.openSession(ctx)
	if err != nil {
		return err
	}
	defer s.Close()
	if !s.allows(policy.StorageMigrate, policy.Target{}) {
		return apperr.New(apperr.CodeAccessDenied, "only an admin can migrate storage", nil)
	}
	if storageURL == s.cfg.Storage {
		return nil
	}
	next := *s.cfg
	next.Storage = storageURL
	targetApp := *a
	targetApp.Storage = nil
	target, err := targetApp.openStorage(ctx, &next)
	if err != nil {
		return err
	}
	return a.migrateStorage(ctx, s, target, &next)
}

type migrationRef struct {
	kind  storage.Kind
	scope string
	rev   digest.Digest
}

func migrationRefs(ctx context.Context, s *session) ([]migrationRef, error) {
	return collectRefs(ctx, s, true)
}

// collectRefs lists every object of the workspace this device can verify.
// A strict listing refuses to leave scopes unexamined, as a migration must;
// following a migration copies what it can find.
func collectRefs(ctx context.Context, s *session, strict bool) ([]migrationRef, error) {
	refs := []migrationRef{}
	for _, rev := range s.view.Digests() {
		refs = append(refs, migrationRef{storage.KindControl, "", rev})
	}
	resources, unexamined, err := s.environmentResources(ctx)
	if err != nil {
		return nil, err
	}
	if strict && unexamined != 0 {
		return nil, apperr.New(apperr.CodeInvalidArgument, "too many storage scopes to migrate safely", nil)
	}
	for _, resource := range resources {
		scope := storage.StateScope(s.workspace, resource.resource)
		sv, err := s.loadResource(ctx, resource.resource)
		if apperr.Is(err, apperr.CodeArtifactNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if len(sv.MissingParents()) != 0 {
			return nil, wspError(wsp.ErrRollback)
		}
		for rev := range sv.States {
			refs = append(refs, migrationRef{storage.KindState, scope, rev})
		}
		records, err := wsp.LoadCompactions(ctx, s.store, s.head, s.workspace, resource.resource)
		if err != nil {
			return nil, wspError(err)
		}
		for _, record := range records {
			refs = append(refs, migrationRef{storage.KindCompaction, scope, record.Digest})
		}
		bundles, err := wsp.LoadKeys(ctx, s.store, s.view, s.workspace, resource.resource)
		if err != nil {
			return nil, wspError(err)
		}
		// A listing may be stale: the bundle every revision names is copied
		// too, or the copy could not be opened, and so is every parent bundle
		// storage still holds.
		type want struct {
			rev      digest.Digest
			required bool
		}
		var wanted []want
		for _, st := range sv.States {
			wanted = append(wanted, want{st.Keys, true})
		}
		for _, k := range bundles {
			for _, p := range k.Parents {
				wanted = append(wanted, want{p, false})
			}
		}
		for len(wanted) > 0 {
			w := wanted[len(wanted)-1]
			wanted = wanted[:len(wanted)-1]
			if _, ok := bundles[w.rev]; ok {
				continue
			}
			k, err := wsp.FetchKeys(ctx, s.store, s.view, s.workspace, resource.resource, w.rev)
			if !w.required && (errors.Is(err, storage.ErrNotFound) || errors.Is(err, storage.ErrCorrupt) ||
				errors.Is(err, wsp.ErrInvalid) || errors.Is(err, wsp.ErrUnknownStateControl)) {
				// An ancestor nobody can use closes only its own route, as a
				// listing leaves it out.
				continue
			}
			if errors.Is(err, storage.ErrNotFound) {
				return nil, wspError(fmt.Errorf("%w: key bundle %s is missing: %w", wsp.ErrRollback, w.rev, err))
			}
			if err != nil {
				return nil, wspError(err)
			}
			bundles[w.rev] = k
			for _, p := range k.Parents {
				wanted = append(wanted, want{p, false})
			}
		}
		for rev := range bundles {
			refs = append(refs, migrationRef{storage.KindKeys, scope, rev})
		}
	}
	requests, err := wsp.ListJoinRequests(ctx, s.store, s.workspace)
	if err != nil {
		return nil, wspError(err)
	}
	for _, request := range requests {
		refs = append(refs, migrationRef{storage.KindRequest, "", request.Rev})
	}
	sort.Slice(refs, func(i, j int) bool {
		if refs[i].kind != refs[j].kind {
			return refs[i].kind < refs[j].kind
		}
		if refs[i].scope != refs[j].scope {
			return refs[i].scope < refs[j].scope
		}
		return refs[i].rev < refs[j].rev
	})
	return refs, nil
}

func (a *App) migrateStorage(ctx context.Context, s *session, target storage.Store, next *config.ProjectConfig) error {
	refs, err := migrationRefs(ctx, s)
	if err != nil {
		return err
	}
	// A retry may find the objects from an earlier partial copy, but must never
	// mix another workspace or new target-side writes into this migration.
	allowed := map[migrationRef]bool{}
	for _, ref := range refs {
		allowed[ref] = true
	}
	scopes, err := target.Scopes(ctx)
	if err != nil {
		return storageError(err)
	}
	if len(scopes) > a.Limits.examinedScopes() {
		return apperr.New(apperr.CodeInvalidArgument, "destination has too many scopes to inspect safely", nil)
	}
	for _, kind := range []storage.Kind{storage.KindControl, storage.KindRequest, storage.KindState, storage.KindCompaction, storage.KindKeys} {
		buckets := []string{""}
		if kind == storage.KindState || kind == storage.KindCompaction || kind == storage.KindKeys {
			buckets = scopes
		}
		for _, scope := range buckets {
			revs, err := target.Discover(ctx, kind, scope)
			if err != nil {
				return storageError(err)
			}
			for _, rev := range revs {
				if !allowed[migrationRef{kind, scope, rev}] {
					return apperr.New(apperr.CodeInvalidArgument, "destination contains data outside this migration; choose an empty destination", nil)
				}
			}
		}
	}
	if err := copyRefs(ctx, s, target, refs, false); err != nil {
		return err
	}
	lock, err := a.lockProject(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()
	fresh, err := a.openSession(ctx)
	if err != nil {
		return err
	}
	defer fresh.Close()
	after, err := migrationRefs(ctx, fresh)
	if err != nil {
		return err
	}
	if !slices.Equal(refs, after) {
		return apperr.New(apperr.CodeInvalidArgument, "source changed during migration; pause team writes and retry", nil)
	}
	current, err := a.loadProject()
	if err != nil {
		return err
	}
	if current.Storage != s.cfg.Storage || current.ControlGenesis != next.ControlGenesis || current.WorkspaceID != next.WorkspaceID {
		return apperr.New(apperr.CodeInvalidArgument, "workspace configuration changed during migration; retry", nil)
	}
	// Record the move in the Control, in the old storage and the new: a
	// device still holding the old enbu.toml finds it there and follows
	// (followStorage) instead of writing where nobody reads any more.
	if fresh.head.Storage != next.Storage {
		v, err := wsp.UpdateControl(ctx, fresh.store, fresh.view, fresh.signer, func(c *wsp.Control) error {
			c.Storage = next.Storage
			return nil
		})
		if err != nil {
			return wspError(err)
		}
		if err := copyRefs(ctx, fresh, target, []migrationRef{{storage.KindControl, "", v.Digest}}, false); err != nil {
			return err
		}
	}
	// Keep edits made to output names or environments while copying.
	current.Storage = next.Storage
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("migrating storage: %w", err)
	}
	path, err := config.ProjectConfigPathFrom(a.RepositoryDir)
	if err != nil {
		return err
	}
	return config.SaveProjectTo(filepath.Dir(path), current)
}

// keysPayloadBytes reads the payload of a key bundle being migrated and checks
// it is the one its signed head names.
func keysPayloadBytes(ctx context.Context, s *session, ref migrationRef, head []byte) ([]byte, error) {
	workspace, resource, err := wsp.KeysResource(head)
	if err != nil {
		return nil, wspError(err)
	}
	k, err := wsp.VerifyKeys(s.view, workspace, resource, ref.rev, head)
	if err != nil {
		return nil, wspError(err)
	}
	p, err := wsp.ReadKeysPayload(ctx, s.store, k)
	if err != nil {
		return nil, wspError(err)
	}
	return wsp.EncodeKeysPayload(*p)
}

// copyRefs copies refs from s's storage to target, checking each signed head
// and payload against its name and reading it back. With skipPresent, an
// object target already holds is left as it is.
func copyRefs(ctx context.Context, s *session, target storage.Store, refs []migrationRef, skipPresent bool) error {
	for _, ref := range refs {
		if skipPresent {
			if _, err := target.FetchHead(ctx, ref.kind, ref.scope, ref.rev); err == nil {
				continue
			} else if !errors.Is(err, storage.ErrNotFound) {
				return storageError(err)
			}
		}
		head, err := s.store.FetchHead(ctx, ref.kind, ref.scope, ref.rev)
		if err != nil {
			return storageError(err)
		}
		object := storage.Object{Kind: ref.kind, Scope: ref.scope, Rev: ref.rev, Head: head}
		if ref.kind == storage.KindState {
			workspace, resource, decodeErr := wsp.StateResource(head)
			if decodeErr != nil {
				return wspError(decodeErr)
			}
			state, verifyErr := wsp.VerifyRevision(s.view, workspace, resource, ref.rev, head)
			if verifyErr != nil {
				return wspError(verifyErr)
			}
			object.Payload, err = wsp.ReadCiphertext(ctx, s.store, state)
			if err != nil {
				return storageError(err)
			}
		}
		if ref.kind == storage.KindKeys {
			payload, err := keysPayloadBytes(ctx, s, ref, head)
			if err != nil {
				return err
			}
			object.Payload = payload
		}
		if err := target.Publish(ctx, object); err != nil {
			return storageError(err)
		}
		got, err := target.FetchHead(ctx, ref.kind, ref.scope, ref.rev)
		if err != nil {
			return storageError(err)
		}
		if !bytes.Equal(got, head) {
			return storageError(storage.ErrCorrupt)
		}
		if ref.kind == storage.KindState || ref.kind == storage.KindKeys {
			got, err = storage.ReadPayload(ctx, target, ref.kind, ref.scope, ref.rev, storage.MaxPayloadBytes)
			if err != nil {
				return storageError(err)
			}
			if !bytes.Equal(got, object.Payload) {
				return storageError(storage.ErrCorrupt)
			}
		}
	}
	return nil
}

// followStorage moves this device to the storage the Control head names, when
// enbu.toml still names another: an admin migrated the workspace
// (ChangeStorage). It first copies there whatever this device can verify and
// the new storage lacks, such as a write that landed in the old storage after
// the migration copied it, then saves the new URL to enbu.toml and opens the
// workspace there. A device whose storage is fixed (a storage override, or a
// store handed in) stays where it is.
func (a *App) followStorage(ctx context.Context, s *session, hops int) (*session, error) {
	to := s.head.Storage
	if to == "" || to == s.cfg.Storage || a.StorageURL != "" || a.Storage != nil {
		return s, nil
	}
	defer s.Close()
	// Each move is signed by an admin, but a Control that names storage
	// whose head names other storage again must not move this device
	// around forever.
	if hops >= maxStorageHops {
		return nil, apperr.New(apperr.CodeStorageMoved, "the workspace's storage keeps moving", apperr.Params{"storage": to})
	}
	next := *s.cfg
	next.Storage = to
	moved, err := a.moveTo(ctx, s, &next)
	if err != nil {
		// GitHub's refusal already says what to ask for; anything else is
		// named as the move this device could not follow.
		if apperr.Is(err, apperr.CodeGHCRAccessDenied) {
			return nil, err
		}
		return nil, apperr.Wrap(apperr.CodeStorageMoved, "could not follow the workspace to its new storage", err, apperr.Params{"storage": to})
	}
	return a.openControlHops(ctx, moved, hops+1)
}

// maxStorageHops bounds how many storage moves one open follows.
const maxStorageHops = 4

func (a *App) moveTo(ctx context.Context, s *session, next *config.ProjectConfig) (*config.ProjectConfig, error) {
	target, err := a.workspaceStorage(ctx, next)
	if err != nil {
		return nil, err
	}
	refs, err := collectRefs(ctx, s, false)
	if err != nil {
		return nil, err
	}
	if err := copyRefs(ctx, s, target, refs, true); err != nil {
		return nil, err
	}
	lock, err := a.lockProject(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = lock.Close() }()
	current, err := a.loadProject()
	if err != nil {
		return nil, err
	}
	if current.WorkspaceID != next.WorkspaceID || current.ControlGenesis != next.ControlGenesis {
		return nil, apperr.New(apperr.CodeConflict, "workspace configuration changed while following its storage; retry", nil)
	}
	if current.Storage == next.Storage {
		return current, nil // another process here followed first
	}
	current.Storage = next.Storage
	path, err := config.ProjectConfigPathFrom(a.RepositoryDir)
	if err != nil {
		return nil, err
	}
	if err := config.SaveProjectTo(filepath.Dir(path), current); err != nil {
		return nil, err
	}
	return current, nil
}
