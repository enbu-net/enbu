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

// ProgressStep reports that an operation started or finished one of its
// steps.
type ProgressStep struct {
	Op     Operation  `json:"op"`
	Step   Step       `json:"step"`
	Status StepStatus `json:"status"`
}

// Operation names an operation in progress events, and what a write does to
// a resource with no trusted revision (onMissing).
type Operation string

const (
	OpAdd     Operation = "add"
	OpEdit    Operation = "edit"
	OpDelete  Operation = "delete"
	OpRemove  Operation = "remove"
	OpImport  Operation = "import"
	OpPush    Operation = "push"
	OpPull    Operation = "pull"
	OpResolve Operation = "resolve"
	OpSync    Operation = "sync"
)

type Step string

const (
	StepFetch   Step = "fetch"
	StepEncrypt Step = "encrypt"
	StepPush    Step = "push"
	StepDecrypt Step = "decrypt"
	StepWrite   Step = "write"
)

// StepStatus says whether a step started or finished.
type StepStatus string

const (
	StepStart StepStatus = "start"
	StepDone  StepStatus = "done"
)

// EventHandler receives an operation's progress.
type EventHandler interface {
	OnStepProgress(step ProgressStep)
}
