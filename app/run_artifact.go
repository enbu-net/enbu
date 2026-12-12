package app

import (
	"bytes"
	"context"
	"encoding/hex"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/dotenv"
	"github.com/enbu-net/enbu/pkg/environment"
)

// ArtifactRunEnvironment reads the verified view that a pull would install
// at path, without touching the working copy. An empty path selects .env at
// the repository root.
func (a *App) ArtifactRunEnvironment(ctx context.Context, where ArtifactLocation, path string) (_ *PulledEnvironment, err error) {
	defer normalizeError(&err)
	if path == "" {
		path = ".env"
	}
	path, err = a.artifactPath(path)
	if err != nil {
		return nil, err
	}
	s, err := a.artifactSession(ctx, where)
	if err != nil {
		return nil, err
	}
	defer s.close()
	plan, err := s.planOutput(ctx, path)
	if err != nil {
		return nil, err
	}
	if plan.view.Material.Identity().Size > environment.MaxFileBytes {
		return nil, environment.FileTooLarge(path)
	}
	var data bytes.Buffer
	if err := s.WriteView(ctx, plan.view, &data); err != nil {
		return nil, err
	}
	if err := s.savePin(ctx); err != nil {
		return nil, err
	}
	// Approvals follow an Artifact within its scope. A different Artifact
	// using the same file name must ask again.
	doc, err := dotenv.ParseDocument(data.Bytes())
	if err != nil {
		return nil, apperr.Wrap(apperr.CodeOutputUnreadable, "cannot read dotenv file", err, apperr.Params{"file": path})
	}
	return &PulledEnvironment{
		workspace: where.Workspace, genesis: where.Genesis,
		resource: "artifact/" + where.Scope + "/" + hex.EncodeToString(plan.id[:]),
		Output:   path, Variables: doc.Values(),
	}, nil
}

// PulledEnvironment binds execution approvals to one verified Artifact.
type PulledEnvironment struct {
	Output                       string
	Variables                    map[string]string
	workspace, genesis, resource string
}
