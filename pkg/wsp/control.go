package wsp

import (
	"bytes"
	"slices"
	"sort"
	"strings"

	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/opencontainers/go-digest"
)

const MaxPrincipals = 1024

// Principal is a trusted device. What it may do comes from its role bindings
// and the policy, never from the principal itself.
type Principal struct {
	ID        signing.DeviceID  `cbor:"id"`
	Signing   signing.PublicKey `cbor:"signing"`
	Recipient string            `cbor:"recipient"`
	// Name is what the device called itself in its join request, which the
	// admin who approved it saw. It only helps people tell devices apart:
	// the fingerprint, not the name, identifies a device.
	Name string `cbor:"name,omitempty"`
	// Requests are the join requests of this device listed when it was
	// approved. They were answered: once the device is removed, only a
	// request it files again asks to join.
	Requests []digest.Digest `cbor:"requests,omitempty"`
}

// Control lists the principals trusted by a workspace, the roles given to
// them, the environments it knows, and the policy that decides what each
// principal may do. Controls form a DAG: a normal update has one parent, a
// fork resolution names every head it joins. A child is valid only when its
// parent's policy allows the change, signed by its author.
type Control struct {
	Workspace  string           `cbor:"workspace"`
	Parents    []digest.Digest  `cbor:"parents"` // sorted, unique; empty only at genesis
	Height     uint64           `cbor:"height"`  // a hint for display; never used for security
	Principals []Principal      `cbor:"principals"`
	Author     signing.DeviceID `cbor:"author"`
	// Compactions are the compaction records in force, by resource. A record
	// excuses removed revisions only while the Control head lists it.
	Compactions []CompactionSet `cbor:"compactions,omitempty"` // sorted by unique resource
	// Bindings give principals roles; the policy decides what a role allows.
	Bindings []Binding `cbor:"bindings,omitempty"` // sorted, unique
	// Envs are the environments the policy decides about, by resource.
	Envs []Env `cbor:"envs,omitempty"` // sorted by unique resource
	// Policy is the Rego module (package enbu) that decides.
	Policy []byte `cbor:"policy"`
	// Takeovers are the heads, by resource, that this Control's author
	// vouches for when the Control takes away their author's right to write
	// that resource. Unlike everything above, they belong to this Control
	// alone: a child does not inherit them. Readers keep a head only from
	// someone the policy lets write it, and a head whose author lost that
	// right only when the Control that took it away lists the head, so
	// every device decides alike whatever it had seen (session.trustedHeads).
	Takeovers []TakeoverSet `cbor:"takeovers,omitempty"` // sorted by unique resource
	// Kept are the parents of a resolution whose branches it keeps although
	// the merge would discard them (MergeKeeping): the branch its author's
	// device accepted first. Like Takeovers they belong to this Control alone.
	Kept []digest.Digest `cbor:"kept,omitempty"` // sorted, unique, a subset of Parents
	// Storage is the storage URL the workspace lives in once an admin moved
	// it (storage.migrate); empty means the one enbu.toml names. A device
	// that finds this Control in other storage moves there, so a device
	// still holding an old enbu.toml stops writing where nobody reads.
	Storage string `cbor:"storage,omitempty"`
	// Successor is the workspace founded again from this DAG (policy.change);
	// like Storage, a child inherits it. A device that finds it follows the
	// workspace there.
	Successor *Successor `cbor:"successor,omitempty"`
}

// maxStorageURL bounds Control.Storage.
const maxStorageURL = 2048

// Verified is a Control whose signature chain has been checked. Digest is the
// digest of the stored SignedControl bytes.
type Verified struct {
	Control
	Digest digest.Digest
}

func (c *Control) Principal(id signing.DeviceID) (Principal, bool) {
	// A verified Control lists its principals sorted by id, so look up by
	// halves; a Control being edited may not be sorted yet.
	if i, ok := slices.BinarySearchFunc(c.Principals, id, func(p Principal, id signing.DeviceID) int {
		return strings.Compare(string(p.ID), string(id))
	}); ok {
		return c.Principals[i], true
	}
	for _, p := range c.Principals {
		if p.ID == id {
			return p, true
		}
	}
	return Principal{}, false
}

// SameMembers reports whether c and o list the same principals with the same
// keys, names and roles, the same environment labels and the same policy:
// whether who may do what is unchanged. They may differ in their compactions
// and in which unlabeled environments they list, since the policy decides
// about an unlisted environment as about an unlabeled one.
func (c *Control) SameMembers(o *Control) bool {
	cc, oc := c.canonical(), o.canonical()
	return samePrincipals(cc.Principals, oc.Principals) && slices.Equal(cc.Bindings, oc.Bindings) && bytes.Equal(cc.Policy, oc.Policy) && sameLabels(&cc, &oc) && sameLabels(&oc, &cc)
}

// sameLabels reports whether every environment c lists has the labels o
// gives it, none when o does not list it.
func sameLabels(c, o *Control) bool {
	for _, e := range c.Envs {
		other, _ := o.Env(e.Resource)
		if !slices.Equal(e.Labels, other.Labels) {
			return false
		}
	}
	return true
}

// Recipients returns the age recipients of every principal. It is the only
// source of the encryption recipient set.
func (c *Control) Recipients() []string {
	out := make([]string, len(c.Principals))
	for i, p := range c.Principals {
		out[i] = p.Recipient
	}
	return out
}

// Validate checks the structure of a Control, independent of who signed it.
func (c *Control) Validate() error {
	if err := c.validateStructure(); err != nil {
		return err
	}
	for _, p := range c.Principals {
		if err := validatePrincipal(p); err != nil {
			return err
		}
	}
	return nil
}

// validatePrincipal checks one principal's keys and name.
func validatePrincipal(p Principal) error {
	if err := p.Signing.Validate(); err != nil {
		return invalid("principal %s: %v", p.ID, err)
	}
	// A device id names exactly one key; anything else is a swapped key.
	if p.ID != p.Signing.DeviceID() {
		return invalid("principal %s does not match its signing key", p.ID)
	}
	if _, err := age.ParseRecipient(p.Recipient); err != nil {
		return invalid("principal %s recipient: %v", p.ID, err)
	}
	if err := ValidateDeviceName(p.Name); err != nil {
		return invalid("principal %s: %v", p.ID, err)
	}
	return nil
}

// validateStructure is Validate without checking each principal's keys,
// which a Control read from storage checks only for the principals it adds.
func (c *Control) validateStructure() error {
	if c.Workspace == "" {
		return invalid("control has no workspace")
	}
	if len(c.Storage) > maxStorageURL {
		return invalid("control storage URL is too long")
	}
	if err := c.Successor.validate(); err != nil {
		return err
	}
	if len(c.Parents) == 0 {
		if c.Height != 0 {
			return invalid("genesis control has a height")
		}
	} else if c.Height == 0 {
		return invalid("control with parents has height 0")
	}
	if len(c.Parents) > MaxPrincipals {
		return invalid("control has too many parents")
	}
	if err := validSorted(c.Parents, validDigest, "control parents"); err != nil {
		return err
	}
	if err := c.Author.Validate(); err != nil {
		return invalid("control author: %v", err)
	}
	if n := len(c.Principals); n == 0 || n > MaxPrincipals {
		return invalid("control must have 1..%d principals", MaxPrincipals)
	}
	for i, p := range c.Principals {
		if i > 0 && c.Principals[i-1].ID >= p.ID {
			return invalid("principals must be sorted by unique device id")
		}
	}
	if err := validResourceSets(c.Compactions, compactionSets); err != nil {
		return err
	}
	if err := validResourceSets(c.Takeovers, takeoverSets); err != nil {
		return err
	}
	if err := c.validateKept(); err != nil {
		return err
	}
	return c.validateRoster()
}

// Canonical sorts principals so equal sets share one encoding.
func (c *Control) canonical() Control {
	out := *c
	out.Principals = append([]Principal(nil), out.Principals...)
	sort.Slice(out.Principals, func(i, j int) bool { return out.Principals[i].ID < out.Principals[j].ID })
	out.Bindings = slices.Clone(out.Bindings)
	slices.SortFunc(out.Bindings, compareBindings)
	out.Bindings = slices.Compact(out.Bindings)
	envs := make([]Env, len(out.Envs))
	for i, e := range out.Envs {
		e.Labels = slices.Clone(e.Labels)
		slices.Sort(e.Labels)
		e.Labels = slices.Compact(e.Labels)
		if len(e.Labels) == 0 {
			e.Labels = nil
		}
		envs[i] = e
	}
	slices.SortFunc(envs, compareEnvs)
	out.Envs = envs
	if len(out.Bindings) == 0 {
		out.Bindings = nil
	}
	if len(out.Envs) == 0 {
		out.Envs = nil
	}
	return out
}
