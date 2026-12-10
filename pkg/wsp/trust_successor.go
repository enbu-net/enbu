package wsp

import (
	"fmt"

	"github.com/opencontainers/go-digest"
)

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
// its successors, to pinned. It follows the whole recorded chain, however
// long: a bound would let a genesis this device left look new again.
func (p Pins) succeeds(from, pinned digest.Digest) bool {
	seen := map[digest.Digest]bool{}
	for at := from; !seen[at]; {
		seen[at] = true
		next, ok := p.Succeeded[at]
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
// one change. A workspace this device already moved past to (another checkout
// followed further) keeps its pin, and enbu.toml then follows on from to. It
// refuses any other pin, so a follow that went stale never pins a genesis
// behind the one this device trusts.
func (p *Pins) Succeed(from Root, to digest.Digest, repo string) error {
	if err := validDigest(to); err != nil {
		return invalid(msgTrustedGenesis, err)
	}
	if other := p.repoConflict(from, repo, PinFirst); other != (Root{}) {
		return &TrustRootChangedError{Pinned: other, Configured: from}
	}
	cur, ok := p.Workspaces[from.Workspace]
	passed := ok && cur != to && p.succeeds(to, cur)
	if ok && cur != from.Genesis && cur != to && !passed {
		return &TrustRootChangedError{Pinned: Root{Workspace: from.Workspace, Genesis: cur}, Configured: Root{Workspace: from.Workspace, Genesis: to}}
	}
	if p.Succeeded == nil {
		p.Succeeded = map[digest.Digest]digest.Digest{}
	}
	p.Succeeded[from.Genesis] = to
	if !passed {
		p.Workspaces[from.Workspace] = to
	}
	if repo != "" {
		p.Repositories[repo] = from.Workspace
	}
	return nil
}

// Passed reports whether this device already moved past root: it recorded
// leaving root's genesis and pins a later successor of it.
func (p Pins) Passed(root Root) bool {
	pinned, ok := p.Workspaces[root.Workspace]
	return ok && pinned != root.Genesis && p.succeeds(root.Genesis, pinned)
}
