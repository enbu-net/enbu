package wsp

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"

	"github.com/opencontainers/go-digest"
)

// CheckpointVersion is the format of an encoded Checkpoint. One of an older
// format is not carried over: it reads as empty.
const CheckpointVersion = 3

// ErrCorruptCheckpoint marks bytes that are no Checkpoint of a format this
// version reads.
var ErrCorruptCheckpoint = errors.New("corrupt checkpoint")

// Checkpoint is what a device has accepted of one workspace under one
// genesis, so storage cannot later show less than it already showed. A head
// is an anchor, not an order: a later view must still contain every accepted
// head, as itself or as an ancestor, and may add newer revisions. Where it is
// kept, and how concurrent processes share it, is the caller's: Checkpoint
// only decides.
type Checkpoint struct {
	Version int                        `json:"version"`
	Control []digest.Digest            `json:"control,omitempty"`
	States  map[string]StateAcceptance `json:"states,omitempty"`
}

// StateAcceptance binds accepted heads to the Control epoch in which this
// observer read them. Revocation checks must start at acceptance, not authorship.
type StateAcceptance struct {
	Heads   []digest.Digest `json:"heads"`
	Control digest.Digest   `json:"control"`
}

// ParseCheckpoint reads an encoded Checkpoint; nil bytes are an empty one.
func ParseCheckpoint(b []byte) (Checkpoint, error) {
	if b == nil {
		return Checkpoint{Version: CheckpointVersion}, nil
	}
	var v struct {
		Version int `json:"version"`
	}
	if err := json.Unmarshal(b, &v); err != nil || v.Version < 1 || v.Version > CheckpointVersion {
		return Checkpoint{}, ErrCorruptCheckpoint
	}
	if v.Version < CheckpointVersion {
		return Checkpoint{Version: CheckpointVersion}, nil
	}
	var c Checkpoint
	if err := json.Unmarshal(b, &c); err != nil {
		return Checkpoint{}, ErrCorruptCheckpoint
	}
	return c, nil
}

// Encode is c as ParseCheckpoint reads it.
func (c Checkpoint) Encode() []byte {
	b, _ := json.MarshalIndent(c, "", "  ") //nolint:errchkjson // digests, strings and maps of them always encode
	return b
}

// Clone is a copy of c sharing nothing a caller may change.
func (c Checkpoint) Clone() Checkpoint {
	out := Checkpoint{Version: c.Version, Control: slices.Clone(c.Control)}
	if c.States != nil {
		out.States = make(map[string]StateAcceptance, len(c.States))
		for k, v := range c.States {
			out.States[k] = StateAcceptance{Heads: slices.Clone(v.Heads), Control: v.Control}
		}
	}
	return out
}

// Resources lists, sorted, the resources c holds accepted heads of, so a
// storage that stops listing one cannot make it disappear unnoticed.
func (c Checkpoint) Resources() []string {
	out := make([]string, 0, len(c.States))
	for resource, state := range c.States {
		if len(state.Heads) > 0 {
			out = append(out, resource)
		}
	}
	sort.Strings(out)
	return out
}

// missingFrom returns the first accepted head that the view no longer holds.
func missingFrom(accepted []digest.Digest, has func(digest.Digest) bool) (digest.Digest, bool) {
	for _, d := range accepted {
		if !has(d) {
			return d, true
		}
	}
	return "", false
}

// AcceptControl records heads, those of a Control view holding has, as the
// accepted Control heads. The view must still hold every head accepted
// before; one that does not is storage showing an older Control DAG than this
// device saw. changed is false when heads are already the accepted ones.
func (c *Checkpoint) AcceptControl(heads []digest.Digest, has func(digest.Digest) bool) (changed bool, err error) {
	if d, gone := missingFrom(c.Control, has); gone {
		return false, fmt.Errorf("%w: accepted control %s is missing from storage", ErrRollback, d)
	}
	if slices.Equal(c.Control, heads) {
		return false, nil
	}
	c.Control = slices.Clone(heads)
	return true, nil
}

// CheckStates rejects a view of resource, graph g, that lacks a head c
// accepted, unless excused reports that a compaction removed it. excused may
// be nil.
func (c Checkpoint) CheckStates(resource string, g *Graph, excused func(digest.Digest) bool) error {
	if d, gone := missingFrom(c.States[resource].Heads, shownOrExcused(g, excused)); gone {
		return fmt.Errorf("%w: %s revision %s is missing from storage", ErrRollback, resource, d)
	}
	return nil
}

func shownOrExcused(g *Graph, excused func(digest.Digest) bool) func(digest.Digest) bool {
	return func(d digest.Digest) bool { return g.Has(d) || excused != nil && excused(d) }
}

// AcceptStates records heads, read under the Control control, as the
// accepted heads of resource, once the view g still holds every head accepted
// before (CheckStates). Only revisions the caller trusts belong here: an
// accepted head is later allowed even if its author has been removed.
// changed is false when nothing changed.
func (c *Checkpoint) AcceptStates(resource string, g *Graph, excused func(digest.Digest) bool, heads []digest.Digest, control digest.Digest) (changed bool, err error) {
	if err := c.CheckStates(resource, g, excused); err != nil {
		return false, err
	}
	heads = slices.Clone(heads)
	sortDigests(heads)
	if prev := c.States[resource]; slices.Equal(prev.Heads, heads) && prev.Control == control {
		return false, nil
	}
	if c.States == nil {
		c.States = map[string]StateAcceptance{}
	}
	c.States[resource] = StateAcceptance{Heads: heads, Control: control}
	return true, nil
}
