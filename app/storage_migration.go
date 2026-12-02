package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/policy"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/wsp"
)

// ChangeStorage copies verified ciphertext and history before changing enbu.toml.
// The team must pause writes until every member has the new enbu.toml: immutable
// OCI objects provide no cross-registry lock or atomic redirect for old clients.
func (a *App) ChangeStorage(ctx context.Context, storageURL string) (err error) {
	defer apperr.NormalizeInto(&err)
	if a.storageOverride() != "" {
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
	// Look again at the source itself: following a move another admin made
	// meanwhile would take this lock a second time and never return.
	pinned := *a
	pinned.Runtime = a.runtimeWith(func(r *Runtime) { r.StorageURL = s.cfg.Storage })
	fresh, err := pinned.openSession(ctx)
	if err != nil {
		return err
	}
	defer fresh.Close()
	if moved := fresh.head.Storage; moved != "" && moved != s.cfg.Storage {
		return apperr.New(apperr.CodeConflict, "another admin moved the workspace during this migration; retry", apperr.Params{"storage": moved})
	}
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
		object, err := migratedObject(ctx, s, ref)
		if err != nil {
			return err
		}
		if err := target.Publish(ctx, object); err != nil {
			return storageError(err)
		}
		if err := checkCopied(ctx, target, object); err != nil {
			return err
		}
	}
	return nil
}

// migratedObject reads ref from s's storage with its payload, checking a
// revision or a key bundle against its signed head.
func migratedObject(ctx context.Context, s *session, ref migrationRef) (storage.Object, error) {
	head, err := s.store.FetchHead(ctx, ref.kind, ref.scope, ref.rev)
	if err != nil {
		return storage.Object{}, storageError(err)
	}
	object := storage.Object{Kind: ref.kind, Scope: ref.scope, Rev: ref.rev, Head: head}
	switch ref.kind {
	case storage.KindState:
		workspace, resource, err := wsp.StateResource(head)
		if err != nil {
			return storage.Object{}, wspError(err)
		}
		state, err := wsp.VerifyRevision(s.view, workspace, resource, ref.rev, head)
		if err != nil {
			return storage.Object{}, wspError(err)
		}
		if object.Payload, err = wsp.ReadCiphertext(ctx, s.store, state); err != nil {
			return storage.Object{}, storageError(err)
		}
	case storage.KindKeys:
		if object.Payload, err = keysPayloadBytes(ctx, s, ref, head); err != nil {
			return storage.Object{}, err
		}
	case storage.KindControl, storage.KindRequest, storage.KindCompaction:
		// The signed head is the whole object.
	case storage.KindPack:
		// Packs only save requests; the new storage builds its own.
		return storage.Object{}, apperr.New(apperr.CodeInternal, "packs are not migrated", nil)
	}
	return object, nil
}

// checkCopied reads object back from target and checks its head and payload.
func checkCopied(ctx context.Context, target storage.Store, object storage.Object) error {
	got, err := target.FetchHead(ctx, object.Kind, object.Scope, object.Rev)
	if err != nil {
		return storageError(err)
	}
	if !bytes.Equal(got, object.Head) {
		return storageError(storage.ErrCorrupt)
	}
	if object.Kind != storage.KindState && object.Kind != storage.KindKeys {
		return nil
	}
	got, err = storage.ReadPayload(ctx, target, object.Kind, object.Scope, object.Rev, storage.MaxPayloadBytes)
	if err != nil {
		return storageError(err)
	}
	if !bytes.Equal(got, object.Payload) {
		return storageError(storage.ErrCorrupt)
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
	if to == "" || to == s.cfg.Storage || a.storageOverride() != "" || a.Storage != nil {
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

// carryResolution copies the Control DAG and its resolution v into every
// storage a joined head moved to and v does not: two admins moved at once,
// one of them may have saved its move already, and it finds the resolution,
// and follows it, only where it now lives.
func (a *App) carryResolution(ctx context.Context, s *session, v *wsp.Verified) error {
	if a.storageOverride() != "" || a.Storage != nil {
		return nil
	}
	refs := []migrationRef{}
	for _, rev := range s.view.Digests() {
		refs = append(refs, migrationRef{storage.KindControl, "", rev})
	}
	refs = append(refs, migrationRef{storage.KindControl, "", v.Digest})
	done := map[string]bool{"": true, s.cfg.Storage: true, v.Storage: true}
	for _, h := range s.view.Heads {
		to := h.Storage
		if done[to] {
			continue
		}
		done[to] = true
		next := *s.cfg
		next.Storage = to
		target, err := a.workspaceStorage(ctx, &next)
		if err != nil {
			return err
		}
		if err := copyRefs(ctx, s, target, refs, true); err != nil {
			return err
		}
	}
	return nil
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
