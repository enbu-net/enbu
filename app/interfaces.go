package app

import (
	"context"

	"github.com/enbu-net/enbu/pkg/identity"
)

type TokenProvider interface {
	LoadToken() (accessToken string, username string, err error)
}

// IdentityStore keeps this device's keys, one set per workspace.
type IdentityStore interface {
	Create(workspaceID string) (*identity.Device, identity.PublicInfo, string, error)
	Load(workspaceID string) (*identity.Device, error)
	Info(workspaceID string) (identity.PublicInfo, error)
	Doctor(context.Context) identity.Diagnosis
}

type RepoDetector interface {
	LoadRepo() (owner, repo string, err error)
}

// ProgressStep reports a step of an operation: Op is a writeOp, Step a
// progressStep and Status a progressStatus.
type ProgressStep struct {
	Op     string `json:"op"`     // "add" | "pull" | "sync" | "delete"
	Step   string `json:"step"`   // "encrypt" | "push" | "pull_secrets" | "pull_recipients" | "reencrypt" | "decrypt" | "write"
	Status string `json:"status"` // "start" | "done"
}

// writeOp names an operation in progress events, and what a write does to a
// resource with no trusted revision (onMissing).
type writeOp string

const (
	opAdd     writeOp = "add"
	opEdit    writeOp = "edit"
	opDelete  writeOp = "delete"
	opRemove  writeOp = "remove"
	opImport  writeOp = "import"
	opPush    writeOp = "push"
	opPull    writeOp = "pull"
	opResolve writeOp = "resolve"
	opSync    writeOp = "sync"
)

type progressStep string

const (
	stepPullSecrets progressStep = "pull_secrets"
	stepEncrypt     progressStep = "encrypt"
	stepPush        progressStep = "push"
	stepDecrypt     progressStep = "decrypt"
	stepWrite       progressStep = "write"
)

type progressStatus string

const (
	statusStart progressStatus = "start"
	statusDone  progressStatus = "done"
)

type EventHandler interface {
	OnProgress(msg string)
	OnStepProgress(step ProgressStep)
	OnConflictRetry(attempt, maxAttempts int)
}
