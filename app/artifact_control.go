package app

import (
	"context"
	"encoding/hex"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/repository"
)

type ArtifactBranch struct {
	Head     string            `json:"head"`
	Members  []string          `json:"members"`
	Bindings []ArtifactBinding `json:"bindings"`
	Grants   []string          `json:"grants"`
	Policy   string            `json:"policy"`
}

type ArtifactBinding struct {
	Device string `json:"device"`
	Role   string `json:"role"`
	Scope  string `json:"scope,omitempty"`
}

func (a *App) artifactBranches(ctx context.Context, where ArtifactLocation, s *artifactSession) (*repository.Controls, error) {
	store, err := a.openStorage(where.Storage)
	if err != nil {
		return nil, err
	}
	s.repo.Store = withManagementCache(store, s.directory)
	return s.repo.ControlGraph(ctx, s.pin.Control)
}

// ArtifactBranches remains available when the normal sync stops at a fork.
func (a *App) ArtifactBranches(ctx context.Context, where ArtifactLocation) (result []ArtifactBranch, err error) {
	defer normalizeError(&err)
	result, _, err = a.artifactBranchStatus(ctx, where)
	return result, err
}

func (a *App) artifactBranchStatus(ctx context.Context, where ArtifactLocation) (result []ArtifactBranch, management *ArtifactManagement, err error) {
	s, err := a.localArtifactSession(ctx, where)
	if err != nil {
		return nil, nil, err
	}
	defer s.close()
	graph, err := a.artifactBranches(ctx, where, s)
	if err != nil {
		return nil, nil, err
	}
	heads := graph.Heads()
	for _, id := range heads {
		c, err := graph.Branch(id)
		if err != nil {
			return nil, nil, err
		}
		if hex.EncodeToString(c.Workspace[:]) != where.Workspace {
			return nil, nil, artifact.ErrAuthority
		}
		branch := ArtifactBranch{Head: hex.EncodeToString(id[:]), Policy: string(c.Policy)}
		for _, member := range c.Members {
			branch.Members = append(branch.Members, hex.EncodeToString(member.Device[:]))
		}
		for _, g := range c.Grants {
			branch.Grants = append(branch.Grants, hex.EncodeToString(g[:]))
		}
		for _, b := range c.Bindings {
			binding := ArtifactBinding{Device: hex.EncodeToString(b.Device[:]), Role: b.Role}
			if b.Scope != nil {
				binding.Scope = hex.EncodeToString(b.Scope[:])
			}
			branch.Bindings = append(branch.Bindings, binding)
		}
		result = append(result, branch)
	}
	return result, artifactManagementStatus(s.pin.Management, where.Selection(), heads), nil
}

func (a *App) ArtifactResolveControl(ctx context.Context, where ArtifactLocation, selected artifact.Digest, reviewed []artifact.Digest) (result artifact.Digest, err error) {
	defer normalizeError(&err)
	s, err := a.localArtifactSession(ctx, where)
	if err != nil {
		return artifact.Digest{}, err
	}
	defer s.close()
	graph, err := a.artifactBranches(ctx, where, s)
	if err != nil {
		return artifact.Digest{}, err
	}
	c, err := graph.Branch(selected)
	if err != nil {
		return artifact.Digest{}, err
	}
	if hex.EncodeToString(c.Workspace[:]) != where.Workspace {
		return artifact.Digest{}, artifact.ErrAuthority
	}
	ids := slices.Clone(reviewed)
	slices.SortFunc(ids, func(a, b artifact.Digest) int { return slices.Compare(a[:], b[:]) })
	request := controlRequest("resolve", append([]artifact.Digest{selected}, ids...)...)
	return a.changeControl(ctx, where, s, graph.Heads(), request, func() (artifact.Digest, error) {
		return s.repo.ResolveControls(ctx, graph, s.scope, selected, ids, s.device.Signer, s.device.Identity)
	})
}

// acceptControl reopens the published root and all data needed by the new
// epoch. A missing dependency or a fork leaves the durable prior pin intact.
func (a *App) acceptControl(ctx context.Context, where ArtifactLocation, s *artifactSession, id artifact.Digest) error {
	store, err := a.openStorage(where.Storage)
	if err != nil {
		return err
	}
	s.repo.Store = withManagementCache(store, s.directory)
	controls, err := s.repo.OpenControls(ctx, id)
	if err != nil {
		return err
	}
	if controls.Head.ID() != id {
		return artifact.ErrControlFork
	}
	var waiting []artifact.Digest
	s.Workspace, s.pending, waiting, err = openArtifactFor(ctx, s.repo, controls, s.device, s.scope, &s.pin, s.directory, repository.LoadOptions{})
	if err != nil {
		return err
	}
	// Only the new epoch must be complete. An old-epoch Commit the cut left
	// out that cannot be kept for recovery yet (its data may never arrive,
	// as after removing the device that wrote it) keeps waiting and is
	// retried on every open.
	if len(s.pending) != 0 {
		return artifact.ErrDependency
	}
	s.pending = append(s.pending, waiting...)
	s.pin.Management = nil
	return s.savePin(ctx)
}
