// Package repository verifies and transfers immutable Artifact objects.
// The parent package owns causal replay, acceptance and merge decisions.
package repository

import (
	"context"
	"encoding/hex"
	"errors"

	agefile "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/signing"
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
	ids, err := r.Store.Discover(ctx, storage.ArtifactControl, "")
	if err != nil {
		return nil, err
	}
	state := newControls()
	l := controlLoader{repo: r, controls: state, visiting: map[artifact.Digest]bool{}}
	if _, err := l.load(ctx, r.Genesis); err != nil {
		return nil, err
	}
	if pinned != (artifact.Digest{}) {
		if _, err := l.load(ctx, pinned); err != nil {
			return nil, err
		}
	}
	for _, ref := range ids {
		id, err := fromAddress(ref)
		if err != nil {
			return nil, err
		}
		if _, err := l.load(ctx, id); err != nil {
			if errors.Is(err, artifact.ErrInvalid) || errors.Is(err, artifact.ErrAuthority) || errors.Is(err, signing.ErrInvalidSignature) || errors.Is(err, storage.ErrNotFound) {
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

type controlLoader struct {
	repo     *Repository
	controls *Controls
	visiting map[artifact.Digest]bool
}

func (l *controlLoader) load(ctx context.Context, id artifact.Digest) (*VerifiedControl, error) {
	if v := l.controls.records[id]; v != nil {
		return v, nil
	}
	if l.visiting[id] || len(l.visiting) >= 1024 || len(l.controls.records) >= 20000 {
		return nil, artifact.ErrInvalid
	}
	l.visiting[id] = true
	defer delete(l.visiting, id)
	frame, err := fetchManagement(ctx, l.repo.Store, storage.ArtifactControl, id)
	if err != nil {
		return nil, err
	}
	draft, err := parseControl(frame, id)
	if err != nil {
		return nil, err
	}
	parents := make([]*VerifiedControl, 0, len(draft.body.Parents))
	for _, id := range draft.body.Parents {
		p, err := l.load(ctx, id)
		if err != nil {
			return nil, err
		}
		parents = append(parents, p)
	}
	v, err := draft.verify(ctx, l.repo.Genesis, parents)
	if err != nil {
		return nil, err
	}
	l.controls.indexVerified(v)
	return v, nil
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
