package wsp

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/opencontainers/go-digest"
)

// maxSuccessions bounds how many recorded successions Check follows from a
// genesis to the one pinned.
const maxSuccessions = 16

// SucceededError means enbu.toml names a genesis this device left for the
// successor its Control head named, and pinned the successor (Succeed): an
// enbu.toml another checkout of the workspace kept, or one this device could
// not save after it moved its trust. The old workspace may be opened only to
// follow its successor again.
type SucceededError struct {
	Configured Root
	Pinned     Root
}

func (e *SucceededError) Error() string {
	return fmt.Sprintf("control genesis %s was founded again as the pinned %s", e.Configured.Genesis, e.Pinned.Genesis)
}

// succeeds reports whether this device recorded moving from genesis, through
// its successors, to pinned.
func (f trustFile) succeeds(from, pinned digest.Digest) bool {
	at := from
	for range maxSuccessions {
		next, ok := f.Succeeded[at]
		if !ok {
			return false
		}
		if next == pinned {
			return true
		}
		at = next
	}
	return false
}

// Succeed moves the pin of from's workspace, and of the enbu.toml at repo,
// from from's genesis to the successor genesis to, and records the move, in
// one write. It refuses unless the workspace still pins from or already pins
// to, so a follow that went stale while another moved further never pins a
// genesis behind the one enbu.toml names.
func (t *Trust) Succeed(ctx context.Context, from Root, to digest.Digest, repo string) error {
	if err := validDigest(to); err != nil {
		return invalid(msgTrustedGenesis, err)
	}
	release, err := lockFile(ctx, t.path, t.clock)
	if err != nil {
		return err
	}
	defer release()
	f, err := t.load()
	if err != nil {
		return err
	}
	if cur, ok := f.Workspaces[from.Workspace]; ok && cur != from.Genesis && cur != to {
		return &TrustRootChangedError{Pinned: Root{Workspace: from.Workspace, Genesis: cur}, Configured: Root{Workspace: from.Workspace, Genesis: to}}
	}
	if f.Succeeded == nil {
		f.Succeeded = map[digest.Digest]digest.Digest{}
	}
	f.Succeeded[from.Genesis] = to
	f.Workspaces[from.Workspace] = to
	if repo != "" {
		f.Repositories[repo] = from.Workspace
	}
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(t.path, b)
}
