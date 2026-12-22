// Package repository verifies and transfers immutable Artifact objects.
// The parent package owns causal replay, acceptance and merge decisions.
package repository

import (
	"context"
	"encoding/hex"
	"sync"

	agefile "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/opencontainers/go-digest"
)

// Repository opens authenticated objects in one immutable storage location.
type Repository struct {
	Store   storage.Store
	Genesis artifact.Digest

	// ControlStage receives every dependency and finally the signed root
	// when the caller needs to persist a retryable management operation.
	ControlStage storage.Store

	// verified holds the Controls this Repository already verified, by
	// address. A Control's verification depends only on its own bytes and
	// its parents under the same genesis, so an operation that opens the
	// Controls again (after publishing, to accept, to refresh) verifies
	// only what is new instead of every Control since genesis.
	verifiedMu sync.Mutex
	verified   map[artifact.Digest]*VerifiedControl
}

func (r *Repository) rememberVerified(v *VerifiedControl) {
	r.verifiedMu.Lock()
	defer r.verifiedMu.Unlock()
	if r.verified == nil {
		r.verified = map[artifact.Digest]*VerifiedControl{}
	}
	r.verified[v.id] = v
}

func (r *Repository) verifiedControl(id artifact.Digest) *VerifiedControl {
	r.verifiedMu.Lock()
	defer r.verifiedMu.Unlock()
	return r.verified[id]
}

func (r *Repository) controlOutput() storage.Store {
	if r.ControlStage != nil {
		return r.ControlStage
	}
	return r.Store
}

// OpenControls advances from genesis, retaining a previously accepted head as
// an input even if a stale listing omits it. Forks need an explicit resolution.
func (r *Repository) OpenControls(ctx context.Context, pinned artifact.Digest) (*Controls, error) {
	state, err := r.ControlGraph(ctx, pinned)
	if err != nil {
		return nil, err
	}
	if state.Head == nil {
		return nil, artifact.ErrControlFork
	}
	return state, nil
}

// ControlGraph exposes verified branches for review even during a fork.
func (r *Repository) ControlGraph(ctx context.Context, pinned artifact.Digest) (*Controls, error) {
	ids, err := r.Store.Discover(ctx, storage.ArtifactControl)
	if err != nil {
		return nil, err
	}
	state := newControls()
	l := newControlLoader(r, state)
	if err := l.load(ctx, r.Genesis); err != nil {
		return nil, err
	}
	if pinned != (artifact.Digest{}) {
		if err := l.load(ctx, pinned); err != nil {
			return nil, err
		}
	}
	for _, ref := range ids {
		id, err := fromAddress(ref)
		if err != nil {
			return nil, err
		}
		if err := l.load(ctx, id); err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			// Only a discovered candidate may be ignored here. Genesis
			// and every ancestor of the pinned head already passed above.
			if skippableControl(err) {
				continue
			}
			return nil, err
		}
	}
	heads := state.Heads()
	if len(heads) == 0 {
		return nil, artifact.ErrAuthority
	}
	if len(heads) == 1 {
		state.Head = state.records[heads[0]]
	}
	return state, nil
}

func fromAddress(ref digest.Digest) (artifact.Digest, error) {
	var id artifact.Digest
	if err := storage.ValidateDigest(ref); err != nil {
		return id, err
	}
	_, err := hex.Decode(id[:], []byte(ref.Encoded()))
	return id, err
}

// OpenEpoch validates the signed wrap set against the policy at its originating
// Control, even when later Controls reused the same epoch key.
func (r *Repository) OpenEpoch(ctx context.Context, controls *Controls, scope artifact.ID, device artifact.Digest, identity agefile.Identity) (*Epoch, error) {
	s := controls.Head.control.space(scope)
	if s == nil {
		return nil, artifact.ErrAuthority
	}
	p, manager, err := controls.epochPlan(scope, s.Keys)
	if err != nil {
		return nil, err
	}
	frame, err := fetchManagement(ctx, r.Store, storage.ArtifactKeys, s.Keys)
	if err != nil {
		return nil, err
	}
	return p.Open(frame, s.Keys, manager, device, identity)
}
