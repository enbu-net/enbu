package app

import (
	"context"

	"github.com/enbu-net/enbu/pkg/identity"
)

// TokenProvider returns the access token and login of the GitHub account in
// use. A nil one is signed out.
type TokenProvider func() (accessToken, username string, err error)

// IdentityStore keeps this device's keys, one set per workspace.
type IdentityStore interface {
	Create(ctx context.Context, workspaceID string) (*identity.Device, identity.PublicInfo, string, error)
	Load(ctx context.Context, workspaceID string) (*identity.Device, error)
	Info(ctx context.Context, workspaceID string) (identity.PublicInfo, error)
	Doctor(ctx context.Context) identity.Diagnosis
}

// RepoDetector finds the GitHub owner and repository of the Git repository at
// dir, for the default storage.
type RepoDetector func(ctx context.Context, dir string) (owner, repo string, err error)
