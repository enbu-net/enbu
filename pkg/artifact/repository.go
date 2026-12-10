package artifact

import (
	"context"
	"encoding/hex"
	"errors"
	"slices"

	agefile "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/opencontainers/go-digest"
)

var ErrControlFork = errors.New("workspace has concurrent Control heads")

// Repository opens authenticated objects in one immutable storage location.
type Repository struct {
	Store   storage.Store
	Genesis Digest
}

// Controls retains the parents that supplied each Control decision so data
// commits can be verified against their exact authorization point.
type Controls struct {
	Head    *VerifiedControl
	records map[Digest]*VerifiedControl
}

// OpenControls advances from genesis, retaining a previously accepted head as
// an input even if a stale listing omits it. Forks need an explicit resolution.
func (r *Repository) OpenControls(ctx context.Context, pinned Digest) (*Controls, error) {
	ids, err := r.Store.Discover(ctx, storage.ArtifactControl, "")
	if err != nil {
		return nil, err
	}
	state := &Controls{records: map[Digest]*VerifiedControl{}}
	l := controlLoader{repo: r, controls: state, visiting: map[Digest]bool{}}
	if _, err := l.load(ctx, r.Genesis); err != nil {
		return nil, err
	}
	if pinned != (Digest{}) {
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
			if errors.Is(err, ErrInvalid) || errors.Is(err, ErrAuthority) || errors.Is(err, signing.ErrInvalidSignature) || errors.Is(err, storage.ErrNotFound) {
				continue
			}
			return nil, err
		}
	}
	if err := state.findHead(); err != nil {
		return nil, err
	}
	return state, nil
}

func fromAddress(ref digest.Digest) (Digest, error) {
	var id Digest
	if err := storage.ValidateDigest(ref); err != nil {
		return id, err
	}
	_, err := hex.Decode(id[:], []byte(ref.Encoded()))
	return id, err
}

type controlLoader struct {
	repo     *Repository
	controls *Controls
	visiting map[Digest]bool
}

func (l *controlLoader) load(ctx context.Context, id Digest) (*VerifiedControl, error) {
	if v := l.controls.records[id]; v != nil {
		return v, nil
	}
	if l.visiting[id] || len(l.visiting) >= 1024 || len(l.controls.records) >= 20000 {
		return nil, ErrInvalid
	}
	l.visiting[id] = true
	defer delete(l.visiting, id)
	frame, err := l.repo.Store.FetchHead(ctx, storage.ArtifactControl, "", address(id))
	if err != nil {
		return nil, err
	}
	_, draft, err := parseControl(frame, id)
	if err != nil {
		return nil, err
	}
	parents := make([]*VerifiedControl, 0, len(draft.Parents))
	for _, id := range draft.Parents {
		p, err := l.load(ctx, id)
		if err != nil {
			return nil, err
		}
		parents = append(parents, p)
	}
	v, err := VerifyControl(ctx, frame, id, l.repo.Genesis, parents)
	if err != nil {
		return nil, err
	}
	l.controls.records[id] = v
	return v, nil
}

func (c *Controls) findHead() error {
	covered := map[Digest]bool{}
	for _, v := range c.records {
		for _, id := range v.control.Parents {
			covered[id] = true
		}
	}
	for id, v := range c.records {
		if covered[id] {
			continue
		}
		if c.Head != nil {
			return ErrControlFork
		}
		c.Head = v
	}
	if c.Head == nil {
		return ErrAuthority
	}
	return nil
}

// OpenEpoch validates the signed wrap set against the policy at its originating
// Control, even when later Controls reused the same epoch key.
func (r *Repository) OpenEpoch(ctx context.Context, controls *Controls, scope ID, device Digest, identity agefile.Identity) (*Epoch, error) {
	s := controls.Head.control.space(scope)
	if s == nil {
		return nil, ErrAuthority
	}
	origin, err := controls.keyOrigin(scope, s.Keys)
	if err != nil {
		return nil, err
	}
	frame, err := r.Store.FetchHead(ctx, storage.ArtifactKeys, "", address(s.Keys))
	if err != nil {
		return nil, err
	}
	p, manager, err := controls.keyPlan(origin, scope)
	if err != nil {
		return nil, err
	}
	return p.Open(frame, s.Keys, manager, device, identity)
}

func (c *Controls) keyOrigin(scope ID, key Digest) (*VerifiedControl, error) {
	seen := map[Digest]bool{}
	queue := []*VerifiedControl{c.Head}
	var origin *VerifiedControl
	for len(queue) != 0 {
		v := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		if seen[v.id] {
			continue
		}
		seen[v.id] = true
		i := len(queue)
		for _, id := range v.control.Parents {
			prev := c.records[id]
			if s := prev.control.space(scope); s != nil && s.Keys == key {
				queue = append(queue, prev)
			}
		}
		if len(queue) == i {
			if origin != nil {
				return nil, ErrAuthority
			}
			origin = v
		}
	}
	if origin == nil {
		return nil, ErrAuthority
	}
	return origin, nil
}

func (c *Controls) keyPlan(origin *VerifiedControl, scope ID) (KeyPlan, signing.PublicKey, error) {
	plan := KeyPlan{Workspace: origin.Workspace(), Scope: scope, Parents: origin.control.Parents}
	id := origin.control.Author
	manager := origin.control.principal(id)
	if manager == nil {
		return plan, signing.PublicKey{}, ErrAuthority
	}
	if _, err := origin.Writer(scope, id); err != nil {
		return plan, signing.PublicKey{}, err
	}
	for _, p := range origin.control.Members {
		if slices.Contains(origin.decision.Readers(scopeName(scope)), deviceName(p.Device)) {
			plan.Readers = append(plan.Readers, Reader{Device: p.Device, Recipient: p.Recipient})
		}
	}
	return plan, manager.signingKey(), nil
}
