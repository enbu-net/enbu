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
}

// CompactionSet lists the records in force for one resource.
type CompactionSet struct {
	Resource string          `cbor:"resource"`
	Records  []digest.Digest `cbor:"records"` // sorted, unique, not empty
}

// maxCompactionSet bounds the records one resource lists, beyond the
// MaxCompactions a compaction leaves, so a fork resolution joining several
// compactions still fits.
const maxCompactionSet = 4096

// CompactionRecords returns the records c lists for resource.
func (c Control) CompactionRecords(resource string) []digest.Digest {
	for _, set := range c.Compactions {
		if set.Resource == resource {
			return set.Records
		}
	}
	return nil
}

// SetCompactionRecords makes records the records of resource; none removes it.
func (c *Control) SetCompactionRecords(resource string, records []digest.Digest) {
	records = append([]digest.Digest(nil), records...)
	sortDigests(records)
	records = slices.Compact(records)
	sets := slices.DeleteFunc(cloneCompactions(c.Compactions), func(set CompactionSet) bool { return set.Resource == resource })
	if len(records) > 0 {
		sets = append(sets, CompactionSet{Resource: resource, Records: records})
	}
	slices.SortFunc(sets, func(a, b CompactionSet) int { return strings.Compare(a.Resource, b.Resource) })
	if len(sets) == 0 {
		sets = nil
	}
	c.Compactions = sets
}

func cloneCompactions(sets []CompactionSet) []CompactionSet {
	if sets == nil {
		return nil
	}
	out := make([]CompactionSet, len(sets))
	for i, set := range sets {
		out[i] = CompactionSet{Resource: set.Resource, Records: slices.Clone(set.Records)}
	}
	return out
}

// Verified is a Control whose signature chain has been checked. Digest is the
// digest of the stored SignedControl bytes.
type Verified struct {
	Control
	Digest digest.Digest
}

func (c Control) Principal(id signing.DeviceID) (Principal, bool) {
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
func (c Control) SameMembers(o Control) bool {
	c, o = c.canonical(), o.canonical()
	return samePrincipals(c.Principals, o.Principals) && slices.Equal(c.Bindings, o.Bindings) && bytes.Equal(c.Policy, o.Policy) && sameLabels(c, o) && sameLabels(o, c)
}

// sameLabels reports whether every environment c lists has the labels o
// gives it, none when o does not list it.
func sameLabels(c, o Control) bool {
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
func (c Control) Recipients() []string {
	out := make([]string, len(c.Principals))
	for i, p := range c.Principals {
		out[i] = p.Recipient
	}
	return out
}

// Validate checks the structure of a Control, independent of who signed it.
func (c Control) Validate() error {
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
func (c Control) validateStructure() error {
	if c.Workspace == "" {
		return invalid("control has no workspace")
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
	for i, p := range c.Parents {
		if err := validDigest(p); err != nil {
			return invalid("control parent: %v", err)
		}
		if i > 0 && c.Parents[i-1] >= p {
			return invalid("control parents must be sorted and unique")
		}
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
	for i, set := range c.Compactions {
		if set.Resource == "" {
			return invalid("compactions name no resource")
		}
		if i > 0 && c.Compactions[i-1].Resource >= set.Resource {
			return invalid("compactions must be sorted by unique resource")
		}
		if n := len(set.Records); n == 0 || n > maxCompactionSet {
			return invalid("compactions of %s must list 1..%d records", set.Resource, maxCompactionSet)
		}
		for j, d := range set.Records {
			if err := validDigest(d); err != nil {
				return invalid("compaction record: %v", err)
			}
			if j > 0 && set.Records[j-1] >= d {
				return invalid("compaction records must be sorted and unique")
			}
		}
	}
	return c.validateRoster()
}

func validDigest(d digest.Digest) error {
	if err := d.Validate(); err != nil {
		return err
	}
	if d.Algorithm() != digest.SHA256 {
		return invalid("unsupported digest algorithm")
	}
	return nil
}

// Canonical sorts principals so equal sets share one encoding.
func (c Control) canonical() Control {
	c.Principals = append([]Principal(nil), c.Principals...)
	sort.Slice(c.Principals, func(i, j int) bool { return c.Principals[i].ID < c.Principals[j].ID })
	c.Bindings = slices.Clone(c.Bindings)
	slices.SortFunc(c.Bindings, compareBindings)
	c.Bindings = slices.Compact(c.Bindings)
	envs := make([]Env, len(c.Envs))
	for i, e := range c.Envs {
		e.Labels = slices.Clone(e.Labels)
		slices.Sort(e.Labels)
		e.Labels = slices.Compact(e.Labels)
		if len(e.Labels) == 0 {
			e.Labels = nil
		}
		envs[i] = e
	}
	slices.SortFunc(envs, compareEnvs)
	c.Envs = envs
	if len(c.Bindings) == 0 {
		c.Bindings = nil
	}
	if len(c.Envs) == 0 {
		c.Envs = nil
	}
	return c
}
