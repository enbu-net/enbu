package wsp

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/opencontainers/go-digest"
)

// Root is a trust root: a workspace and the digest of its genesis Control.
type Root struct {
	Workspace string        `json:"workspace"`
	Genesis   digest.Digest `json:"genesis"`
}

// TrustRootChangedError means enbu.toml names a trust root other than the one
// this device first accepted. Anyone who can change enbu.toml (a commit, a pull
// request, a checkout of another branch) could otherwise point the device at a
// Control they founded themselves and receive its secrets.
type TrustRootChangedError struct {
	Pinned     Root
	Configured Root
}

func (e *TrustRootChangedError) Error() string {
	if e.Pinned.Workspace != e.Configured.Workspace {
		return fmt.Sprintf("workspace %s differs from the pinned %s", e.Configured.Workspace, e.Pinned.Workspace)
	}
	return fmt.Sprintf("control genesis %s differs from the pinned %s", e.Configured.Genesis, e.Pinned.Genesis)
}

// PinMode says which existing pins Pin may replace.
type PinMode int

const (
	// PinFirst pins only what is not pinned yet; a different pin is an error.
	PinFirst PinMode = iota
	// PinFounded also moves the repository to the root: founding cannot hand
	// trust to anyone else. The workspace pin must still agree.
	PinFounded
	// PinReplace replaces both pins, after a person confirmed the workspace
	// was re-founded.
	PinReplace
)

// Pins are the trust roots a device first accepted (trust on first use):
// checkpoints are kept per genesis, so without a pin a new genesis would
// simply start an empty history. Both kinds of pin are one value, kept as a
// whole, so they never disagree after a crash. Where Pins are kept is the
// caller's: Pins only decide.
type Pins struct {
	// Workspaces maps a workspace ID to the genesis this device trusts for it,
	// wherever its enbu.toml is.
	Workspaces map[string]digest.Digest `json:"workspaces"`
	// Repositories maps the absolute path of an enbu.toml to the workspace it
	// uses. Both fields live in enbu.toml, so the workspace pin alone would let
	// a commit that changes the workspace ID as well start over with no pin.
	Repositories map[string]string `json:"repositories"`
	// Succeeded maps a genesis this device left, following the successor
	// its Control head named, to the genesis it moved to (Succeed).
	Succeeded map[digest.Digest]digest.Digest `json:"succeeded,omitempty"`
}

// ErrCorruptPins marks pins that cannot be read, or a pin that is not valid.
var ErrCorruptPins = errors.New("corrupt trust pins")

// ParsePins reads encoded Pins; nil bytes are none. Bytes that are no Pins at
// all are an error; an entry that does not hold a valid pin is kept as it
// is, and is an error only for the workspace or checkout it belongs to, so
// one damaged pin does not stop every other workspace on the device.
func ParsePins(b []byte) (Pins, error) {
	p := Pins{Workspaces: map[string]digest.Digest{}, Repositories: map[string]string{}}
	if b == nil {
		return p, nil
	}
	if json.Unmarshal(b, &p) != nil {
		return Pins{}, ErrCorruptPins
	}
	if p.Workspaces == nil {
		p.Workspaces = map[string]digest.Digest{}
	}
	if p.Repositories == nil {
		p.Repositories = map[string]string{}
	}
	return p, nil
}

// Encode is p as ParsePins reads it.
func (p Pins) Encode() []byte {
	b, _ := json.MarshalIndent(p, "", "  ") //nolint:errchkjson // maps of strings always encode
	return b
}

// checkWorkspace fails when the pin of workspace is present but invalid. A
// well-formed digest of another algorithm, pinned by an older version, is a
// pin like any other: it never matches, so a new root reads as changed.
func (p Pins) checkWorkspace(workspace string) error {
	if g, ok := p.Workspaces[workspace]; ok && (workspace == "" || g.Validate() != nil) {
		return fmt.Errorf("%w: the pin of workspace %q; remove that entry and run enbu init again", ErrCorruptPins, workspace)
	}
	return nil
}

// checkRepository fails when the pin of the enbu.toml at repo, or of the
// workspace it names, is present but invalid.
func (p Pins) checkRepository(repo string) error {
	ws, ok := p.Repositories[repo]
	if !ok {
		return nil
	}
	if repo == "" || ws == "" {
		return fmt.Errorf("%w: the pin of %q; remove that entry and run enbu init again", ErrCorruptPins, repo)
	}
	return p.checkWorkspace(ws)
}

// checkRoot fails when a pin that mode does not let root replace is invalid.
func (p Pins) checkRoot(root Root, repo string, mode PinMode) error {
	if mode == PinReplace {
		return nil
	}
	if err := p.checkWorkspace(root.Workspace); err != nil {
		return err
	}
	if repo == "" || mode == PinFounded {
		return nil
	}
	return p.checkRepository(repo)
}

// Pinned returns the root pinned for workspace, or a zero Root.
func (p Pins) Pinned(workspace string) (Root, error) {
	if err := p.checkWorkspace(workspace); err != nil {
		return Root{}, err
	}
	return p.root(workspace), nil
}

// Repository returns the root pinned for the enbu.toml at repo: its workspace
// and the genesis pinned for that workspace, or a zero Root.
func (p Pins) Repository(repo string) (Root, error) {
	if err := p.checkRepository(repo); err != nil {
		return Root{}, err
	}
	ws, ok := p.Repositories[repo]
	if !ok {
		return Root{}, nil
	}
	return Root{Workspace: ws, Genesis: p.Workspaces[ws]}, nil
}

func (p Pins) root(workspace string) Root {
	g, ok := p.Workspaces[workspace]
	if !ok {
		return Root{}
	}
	return Root{Workspace: workspace, Genesis: g}
}

// conflict returns the pinned root mode does not let root replace, or a zero
// Root. repo is the enbu.toml path, or "" when it is unknown.
func (p Pins) conflict(root Root, repo string, mode PinMode) Root {
	if mode == PinReplace {
		return Root{}
	}
	if pinned := p.root(root.Workspace); pinned != (Root{}) && pinned != root {
		return pinned
	}
	return p.repoConflict(root, repo, mode)
}

// repoConflict is the root of another workspace the enbu.toml at repo is
// pinned to, or a zero Root.
func (p Pins) repoConflict(root Root, repo string, mode PinMode) Root {
	if ws, ok := p.Repositories[repo]; ok && repo != "" && mode != PinFounded && ws != root.Workspace {
		return Root{Workspace: ws, Genesis: p.Workspaces[ws]}
	}
	return Root{}
}

// Check returns a *TrustRootChangedError when mode does not let root replace
// what is pinned.
func (p Pins) Check(root Root, repo string, mode PinMode) error {
	if mode == PinReplace {
		return nil
	}
	if err := p.checkRoot(root, repo, mode); err != nil {
		return err
	}
	if pinned := p.conflict(root, repo, mode); pinned != (Root{}) {
		// A recorded succession answers only for its own workspace: an
		// enbu.toml pinned to another one still stops.
		if pinned.Workspace == root.Workspace && p.succeeds(root.Genesis, pinned.Genesis) {
			if other := p.repoConflict(root, repo, mode); other != (Root{}) {
				return &TrustRootChangedError{Pinned: other, Configured: root}
			}
			return &SucceededError{Configured: root, Pinned: pinned}
		}
		return &TrustRootChangedError{Pinned: pinned, Configured: root}
	}
	return nil
}

// Pin records root for its workspace and for the enbu.toml at repo ("" when
// unknown), keeping and reporting a different pin as a *TrustRootChangedError
// unless mode lets it be replaced. It returns the different root that was
// pinned before, for the workspace or the repository, or a zero Root, and
// whether p changed.
func (p *Pins) Pin(root Root, repo string, mode PinMode) (previous Root, changed bool, err error) {
	if root.Workspace == "" {
		return Root{}, false, invalid("trust root has no workspace")
	}
	if err := validDigest(root.Genesis); err != nil {
		return Root{}, false, invalid(msgTrustedGenesis, err)
	}
	// Confirming a new root repairs only its own pins: the pins of other
	// workspaces and checkouts are kept as they were.
	if err := p.checkRoot(root, repo, mode); err != nil {
		return Root{}, false, err
	}
	if pinned := p.conflict(root, repo, mode); pinned != (Root{}) {
		return pinned, false, &TrustRootChangedError{Pinned: pinned, Configured: root}
	}
	previous = p.root(root.Workspace)
	if previous == root {
		previous = Root{}
	}
	if ws, ok := p.Repositories[repo]; ok && repo != "" && ws != root.Workspace && previous == (Root{}) {
		previous = Root{Workspace: ws, Genesis: p.Workspaces[ws]}
	}
	changed = p.Workspaces[root.Workspace] != root.Genesis
	p.Workspaces[root.Workspace] = root.Genesis
	if repo != "" {
		changed = changed || p.Repositories[repo] != root.Workspace
		p.Repositories[repo] = root.Workspace
	}
	return previous, changed, nil
}
