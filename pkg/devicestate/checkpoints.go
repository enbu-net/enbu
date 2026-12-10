package devicestate

import (
	"bytes"
	"context"
	"crypto/sha512"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"sync"

	"github.com/enbu-net/enbu/pkg/clock"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

// Checkpoints keeps the wsp.Checkpoint of one workspace and genesis in a file.
// Every update is a read-modify-write under an OS file lock, so concurrent
// processes cannot overwrite each other.
type Checkpoints struct {
	path  string
	clock clock.Clock
	mu    sync.Mutex
}

// OpenCheckpoints returns the checkpoint file for a workspace under dir. A
// checkpoint belongs to one trust root, so the genesis digest is part of the
// name: pointing the same workspace at a different genesis starts a separate
// history instead of being mistaken for a rollback. Both values are hashed so
// they cannot escape dir.
func OpenCheckpoints(dir, workspace string, genesis digest.Digest, c clock.Clock) *Checkpoints {
	sum := sha512.Sum384([]byte(workspace + "\x00" + string(genesis)))
	return &Checkpoints{clock: c, path: filepath.Join(dir, hex.EncodeToString(sum[:])+".json")}
}

func (c *Checkpoints) read() (wsp.Checkpoint, error) {
	b, err := read(c.path)
	if err != nil {
		return wsp.Checkpoint{}, err
	}
	if cached, ok := parsed.get(c.path, b); ok {
		return cached, nil
	}
	cp, err := wsp.ParseCheckpoint(b)
	if err != nil {
		return wsp.Checkpoint{}, fmt.Errorf("checkpoint file %s: %w", c.path, err)
	}
	parsed.put(c.path, b, cp)
	return cp, nil
}

// parsed keeps the last parse of each checkpoint file with the bytes it came
// from. An operation asks its checkpoint several times (the Control heads,
// each resource's heads, the rollback checks), and decoding the file cost
// more than reading it. The file is still read every time and a parse is
// taken only for the same bytes, so another process's write is seen at once.
var parsed = parses{byPath: map[string]parse{}}

type parses struct {
	mu     sync.Mutex
	byPath map[string]parse
}

type parse struct {
	raw []byte
	cp  wsp.Checkpoint
}

// maxParses bounds the files remembered; the map starts over when full.
const maxParses = 256

func (p *parses) get(path string, raw []byte) (wsp.Checkpoint, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	e, ok := p.byPath[path]
	if !ok || !bytes.Equal(e.raw, raw) {
		return wsp.Checkpoint{}, false
	}
	return e.cp.Clone(), true
}

func (p *parses) put(path string, raw []byte, cp wsp.Checkpoint) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.byPath) >= maxParses {
		clear(p.byPath)
	}
	p.byPath[path] = parse{raw: raw, cp: cp.Clone()}
}

// load reads the checkpoint as it is now.
func (c *Checkpoints) load() (wsp.Checkpoint, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.read()
}

// update runs fn on the current checkpoint while holding the file lock, and
// writes the result back if fn reports a change.
func (c *Checkpoints) update(ctx context.Context, fn func(*wsp.Checkpoint) (bool, error)) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	release, err := lock(ctx, c.path, c.clock)
	if err != nil {
		return err
	}
	defer release()
	cp, err := c.read()
	if err != nil {
		return err
	}
	changed, err := fn(&cp)
	if err != nil || !changed {
		return err
	}
	return write(c.path, cp.Encode())
}

// Control returns the accepted Control heads, or nil if none.
func (c *Checkpoints) Control() ([]digest.Digest, error) {
	cp, err := c.load()
	return cp.Control, err
}

// Resources lists, sorted, the resources this device accepted heads of.
func (c *Checkpoints) Resources() ([]string, error) {
	cp, err := c.load()
	if err != nil {
		return nil, err
	}
	return cp.Resources(), nil
}

// State returns the accepted heads of resource, or nil if none.
func (c *Checkpoints) State(resource string) ([]digest.Digest, error) {
	state, err := c.Accepted(resource)
	return state.Heads, err
}

// Accepted reads heads and their acceptance epoch from the same file snapshot.
func (c *Checkpoints) Accepted(resource string) (wsp.StateAcceptance, error) {
	cp, err := c.load()
	return cp.States[resource], err
}

// AcceptControl records the heads of view as accepted (wsp.Checkpoint.AcceptControl).
func (c *Checkpoints) AcceptControl(ctx context.Context, view *wsp.ControlView) error {
	heads := make([]digest.Digest, len(view.Heads))
	for i, h := range view.Heads {
		heads[i] = h.Digest
	}
	has := func(d digest.Digest) bool { _, ok := view.Get(d); return ok }
	return c.update(ctx, func(cp *wsp.Checkpoint) (bool, error) { return cp.AcceptControl(heads, has) })
}

// CheckStates rejects a view of resource that lacks a head this device
// accepted (wsp.Checkpoint.CheckStates). It records nothing.
func (c *Checkpoints) CheckStates(resource string, g *wsp.Graph, excused func(digest.Digest) bool) error {
	cp, err := c.load()
	if err != nil {
		return err
	}
	return cp.CheckStates(resource, g, excused)
}

// AcceptStates records heads as the accepted heads of resource
// (wsp.Checkpoint.AcceptStates). The check runs under the lock, so a view
// that became stale while the caller was working is rejected rather than
// silently dropped.
func (c *Checkpoints) AcceptStates(ctx context.Context, resource string, g *wsp.Graph, excused func(digest.Digest) bool, heads []digest.Digest, control digest.Digest) error {
	return c.update(ctx, func(cp *wsp.Checkpoint) (bool, error) {
		return cp.AcceptStates(resource, g, excused, heads, control)
	})
}
