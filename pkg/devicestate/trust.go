package devicestate

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/enbu-net/enbu/pkg/clock"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

// Trust keeps this device's wsp.Pins in one file, trust.json, replaced as a
// whole.
type Trust struct {
	path  string
	clock clock.Clock
}

// OpenTrust returns the pins kept in dir.
func OpenTrust(dir string, c clock.Clock) *Trust {
	return &Trust{clock: c, path: filepath.Join(dir, "trust.json")}
}

// located names the trust file in an error about a pin, so a person knows
// which file to repair.
func (t *Trust) located(err error) error {
	if errors.Is(err, wsp.ErrCorruptPins) {
		return fmt.Errorf("trust file %s: %w", t.path, err)
	}
	return err
}

func (t *Trust) load() (wsp.Pins, error) {
	b, err := read(t.path)
	if err != nil {
		return wsp.Pins{}, err
	}
	p, err := wsp.ParsePins(b)
	return p, t.located(err)
}

// change runs fn on the pins under the file lock and writes them back when
// fn reports a change.
func (t *Trust) change(ctx context.Context, fn func(*wsp.Pins) (bool, error)) error {
	release, err := lock(ctx, t.path, t.clock)
	if err != nil {
		return err
	}
	defer release()
	p, err := t.load()
	if err != nil {
		return err
	}
	changed, err := fn(&p)
	if err != nil || !changed {
		return t.located(err)
	}
	return write(t.path, p.Encode())
}

// Pinned returns the root pinned for workspace, or a zero Root.
func (t *Trust) Pinned(workspace string) (wsp.Root, error) {
	p, err := t.load()
	if err != nil {
		return wsp.Root{}, err
	}
	root, err := p.Pinned(workspace)
	return root, t.located(err)
}

// Repository returns the root pinned for the enbu.toml at repo, or a zero Root.
func (t *Trust) Repository(repo string) (wsp.Root, error) {
	p, err := t.load()
	if err != nil {
		return wsp.Root{}, err
	}
	root, err := p.Repository(repo)
	return root, t.located(err)
}

// Check returns a *wsp.TrustRootChangedError when mode does not let root
// replace what is pinned (wsp.Pins.Check).
func (t *Trust) Check(root wsp.Root, repo string, mode wsp.PinMode) error {
	if mode == wsp.PinReplace {
		return nil
	}
	p, err := t.load()
	if err != nil {
		return err
	}
	return t.located(p.Check(root, repo, mode))
}

// Pin records root (wsp.Pins.Pin) and returns the different root pinned
// before, or a zero Root.
func (t *Trust) Pin(ctx context.Context, root wsp.Root, repo string, mode wsp.PinMode) (wsp.Root, error) {
	var previous wsp.Root
	err := t.change(ctx, func(p *wsp.Pins) (bool, error) {
		prev, changed, err := p.Pin(root, repo, mode)
		previous = prev
		return changed, err
	})
	return previous, err
}

// Succeed moves the pin of from's workspace to its successor genesis to
// (wsp.Pins.Succeed).
func (t *Trust) Succeed(ctx context.Context, from wsp.Root, to digest.Digest, repo string) error {
	return t.change(ctx, func(p *wsp.Pins) (bool, error) { return true, p.Succeed(from, to, repo) })
}

// Passed reports whether this device already moved past root (wsp.Pins.Passed).
func (t *Trust) Passed(root wsp.Root) (bool, error) {
	p, err := t.load()
	if err != nil {
		return false, err
	}
	return p.Passed(root), nil
}
