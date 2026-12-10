package wsp

import (
	"bytes"
	"slices"
	"strings"

	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/opencontainers/go-digest"
)

// controlBody is how a Control is signed and stored: what it changes in its
// first parent, or, for the genesis, everything it lists. A Control that
// listed every principal again would grow with the team, and the DAG with
// the square of it: a thousand devices approved one by one would be a
// gigabyte for every new device to read. The Control a body makes is a
// function of its parents' content and the body alone, both covered by
// signatures (a parent by its digest), so a signer commits to exactly one
// Control, as with a full listing.
//
// Every list is sorted and unique, and names only what changes: putting a
// principal or environment that is already there as it is, dropping one
// that is not there, binding what is bound and unbinding what is not are all
// invalid, so a change has one encoding. Dropping a principal or an
// environment does not drop the bindings and compactions that name it; the
// body unbinds and drops them too, or the result does not validate.
type controlBody struct {
	Workspace string           `cbor:"workspace"`
	Parents   []digest.Digest  `cbor:"parents"` // sorted, unique; empty only at genesis
	Height    uint64           `cbor:"height"`
	Author    signing.DeviceID `cbor:"author"`
	// Put adds principals or replaces the one with the same id (a rename).
	Put  []Principal        `cbor:"put,omitempty"`  // sorted by unique id
	Drop []signing.DeviceID `cbor:"drop,omitempty"` // sorted, unique
	// Bind and Unbind give and take role bindings.
	Bind   []Binding `cbor:"bind,omitempty"`   // sorted, unique
	Unbind []Binding `cbor:"unbind,omitempty"` // sorted, unique
	// PutEnvs adds environments or replaces their labels.
	PutEnvs  []Env    `cbor:"put_envs,omitempty"`  // sorted by unique resource
	DropEnvs []string `cbor:"drop_envs,omitempty"` // sorted, unique
	// PutCompactions sets the records of a resource; DropCompactions clears them.
	PutCompactions  []CompactionSet `cbor:"put_compactions,omitempty"`  // sorted by unique resource
	DropCompactions []string        `cbor:"drop_compactions,omitempty"` // sorted, unique
	// Policy is the new policy, omitted when it is unchanged. The genesis
	// always names one.
	Policy []byte `cbor:"policy,omitempty"`
	// Takeovers are the Control's own (Control.Takeovers): no parent has
	// them, so they are stored whole.
	Takeovers []TakeoverSet `cbor:"takeovers,omitempty"`
	// Kept is the Control's own too (Control.Kept).
	Kept []digest.Digest `cbor:"kept,omitempty"`
	// Storage is the new storage URL, omitted when it is unchanged.
	Storage string `cbor:"storage,omitempty"`
	// ClearStorage returns the workspace to the storage enbu.toml first
	// named: the merge of two moves to different storage moves nowhere.
	ClearStorage bool `cbor:"clear_storage,omitempty"`
	// Successor is the new successor, omitted when it is unchanged. Nothing
	// clears one: a workspace founded again stays left.
	Successor *Successor `cbor:"successor,omitempty"`
}

// diffControl is the body that turns base into c. base is nil for a genesis.
// Both must be canonical.
func diffControl(base *Control, c *Control) controlBody {
	b := controlBody{Workspace: c.Workspace, Parents: c.Parents, Height: c.Height, Author: c.Author}
	var from Control
	if base != nil {
		from = *base
	}
	b.Put, b.Drop = diffKeyed(from.Principals, c.Principals, func(p Principal) signing.DeviceID { return p.ID }, samePrincipal)
	b.Bind, b.Unbind = diffSorted(from.Bindings, c.Bindings, compareBindings)
	b.PutEnvs, b.DropEnvs = diffKeyed(from.Envs, c.Envs, func(e Env) string { return e.Resource }, sameEnv)
	b.PutCompactions, b.DropCompactions = diffKeyed(from.Compactions, c.Compactions, func(set CompactionSet) string { return set.Resource },
		func(a, b CompactionSet) bool { return slices.Equal(a.Records, b.Records) })
	if base == nil || !bytes.Equal(from.Policy, c.Policy) {
		b.Policy = c.Policy
	}
	b.Takeovers = c.Takeovers
	b.Kept = c.Kept
	if base == nil || from.Storage != c.Storage {
		b.Storage = c.Storage
		b.ClearStorage = base != nil && c.Storage == ""
	}
	if !sameSuccessor(from.Successor, c.Successor) {
		b.Successor = c.Successor
	}
	return b
}

// diffKeyed is what changes was into now, items named by key: the items of
// now that are new or differ, in now's order, and the keys of was's items now
// lacks, in was's order.
func diffKeyed[T any, K comparable](was, now []T, key func(T) K, same func(a, b T) bool) (put []T, drop []K) {
	before := make(map[K]T, len(was))
	for _, x := range was {
		before[key(x)] = x
	}
	after := make(map[K]bool, len(now))
	for _, x := range now {
		after[key(x)] = true
		if old, ok := before[key(x)]; !ok || !same(old, x) {
			put = append(put, x)
		}
	}
	for _, x := range was {
		if !after[key(x)] {
			drop = append(drop, key(x))
		}
	}
	return put, drop
}

// diffSorted returns what is in now but not in was, and what is in was but
// not in now, of two sorted, unique lists.
func diffSorted[T any](was, now []T, compare func(a, b T) int) (added, removed []T) {
	i, j := 0, 0
	for i < len(was) || j < len(now) {
		switch {
		case i == len(was):
			added = append(added, now[j])
			j++
		case j == len(now):
			removed = append(removed, was[i])
			i++
		default:
			switch c := compare(was[i], now[j]); {
			case c < 0:
				removed = append(removed, was[i])
				i++
			case c > 0:
				added = append(added, now[j])
				j++
			default:
				i++
				j++
			}
		}
	}
	return added, removed
}

func samePrincipal(a, b Principal) bool {
	return a.ID == b.ID && a.Signing.Alg == b.Signing.Alg && bytes.Equal(a.Signing.Bytes, b.Signing.Bytes) && a.Recipient == b.Recipient && a.Name == b.Name
}

func sortedUnique[T any](list []T, compare func(a, b T) int) bool {
	for i := 1; i < len(list); i++ {
		if compare(list[i-1], list[i]) >= 0 {
			return false
		}
	}
	return true
}

func comparePrincipals(a, b Principal) int { return strings.Compare(string(a.ID), string(b.ID)) }

func compareCompactionSets(a, b CompactionSet) int { return strings.Compare(a.Resource, b.Resource) }

// applyControl makes the Control body describes from base, nil for a genesis.
// It checks that the body is canonical and changes only what it names, and
// validates every principal it puts; the principals it keeps were validated
// with base. The caller validates the structure of the result.
func applyControl(base *Control, b *controlBody) (Control, error) {
	if (base == nil) != (len(b.Parents) == 0) {
		return Control{}, invalid("control body does not match its base")
	}
	var from Control
	if base != nil {
		from = *base
	}
	if !sortedUnique(b.Put, comparePrincipals) || !sortedUnique(b.Drop, func(x, y signing.DeviceID) int { return strings.Compare(string(x), string(y)) }) ||
		!sortedUnique(b.Bind, compareBindings) || !sortedUnique(b.Unbind, compareBindings) ||
		!sortedUnique(b.PutEnvs, compareEnvs) || !sortedUnique(b.DropEnvs, strings.Compare) ||
		!sortedUnique(b.PutCompactions, compareCompactionSets) || !sortedUnique(b.DropCompactions, strings.Compare) {
		return Control{}, invalid("control changes must be sorted and unique")
	}
	c := Control{Workspace: b.Workspace, Parents: b.Parents, Height: b.Height, Author: b.Author, Policy: from.Policy, Storage: from.Storage, Successor: from.Successor}

	var err error
	if c.Principals, err = applyKeyed(from.Principals, b.Put, b.Drop, func(p Principal) signing.DeviceID { return p.ID }, samePrincipal, validatePrincipal,
		comparePrincipals, keyedMessages{"control drops %s, which is not a principal", "control puts principal %s unchanged", "control both drops and puts %s"}); err != nil {
		return Control{}, err
	}
	if c.Bindings, err = applySorted(from.Bindings, b.Bind, b.Unbind, compareBindings); err != nil {
		return Control{}, invalid("role bindings: %v", err)
	}
	if c.Envs, err = applyKeyed(from.Envs, b.PutEnvs, b.DropEnvs, func(e Env) string { return e.Resource }, sameEnv, nil, compareEnvs,
		keyedMessages{"control drops environment %s, which it does not list", "control puts environment %s unchanged", "control both drops and puts environment %s"}); err != nil {
		return Control{}, err
	}
	if c.Compactions, err = applyKeyed(from.Compactions, b.PutCompactions, b.DropCompactions, func(set CompactionSet) string { return set.Resource },
		func(a, b CompactionSet) bool { return slices.Equal(a.Records, b.Records) }, nil, compareCompactionSets,
		keyedMessages{"control drops compactions of %s, which it does not list", "control puts compactions of %s unchanged", "control both drops and puts compactions of %s"}); err != nil {
		return Control{}, err
	}
	if err := applyValues(base, b, &c); err != nil {
		return Control{}, err
	}
	if len(c.Bindings) == 0 {
		c.Bindings = nil
	}
	if len(c.Envs) == 0 {
		c.Envs = nil
	}
	if len(c.Compactions) == 0 {
		c.Compactions = nil
	}
	c.Takeovers = b.Takeovers // validated with the rest of the structure
	c.Kept = b.Kept
	return c, nil
}

// applyValues sets the policy and storage the change b makes to base on c,
// which starts with base's.
func applyValues(base *Control, b *controlBody, c *Control) error {
	if b.Policy != nil {
		if base != nil && bytes.Equal(b.Policy, base.Policy) {
			return invalid("control names its unchanged policy")
		}
		c.Policy = b.Policy
	}
	if b.Storage != "" {
		if base != nil && b.Storage == base.Storage {
			return invalid("control names its unchanged storage")
		}
		c.Storage = b.Storage
	}
	if b.ClearStorage {
		if base == nil || b.Storage != "" || base.Storage == "" {
			return invalid("control clears storage it does not name")
		}
		c.Storage = ""
	}
	if b.Successor != nil {
		if base != nil && sameSuccessor(b.Successor, base.Successor) {
			return invalid("control names its unchanged successor")
		}
		c.Successor = b.Successor
	}
	return nil
}

// keyedMessages are the error messages of applyKeyed, each formatting a key.
type keyedMessages struct{ dropMissing, putUnchanged, dropAndPut string }

// applyKeyed applies a change, items to put and keys to drop, to was, items
// named by key, refusing a change that drops what was lacks, puts an item
// unchanged or both drops and puts one. check, when set, validates each item
// put.
func applyKeyed[T any, K comparable](was, put []T, drop []K, key func(T) K, same func(a, b T) bool, check func(T) error, compare func(a, b T) int, msg keyedMessages) ([]T, error) {
	items := make(map[K]T, len(was)+len(put))
	for _, x := range was {
		items[key(x)] = x
	}
	for _, k := range drop {
		if _, ok := items[k]; !ok {
			return nil, invalid(msg.dropMissing, k)
		}
		delete(items, k)
	}
	for _, x := range put {
		k := key(x)
		if old, ok := items[k]; ok && same(old, x) {
			return nil, invalid(msg.putUnchanged, k)
		}
		if slices.Contains(drop, k) {
			return nil, invalid(msg.dropAndPut, k)
		}
		if check != nil {
			if err := check(x); err != nil {
				return nil, err
			}
		}
		items[k] = x
	}
	out := make([]T, 0, len(items))
	for _, x := range items {
		out = append(out, x)
	}
	slices.SortFunc(out, compare)
	return out, nil
}

// applySorted adds and removes items of a sorted, unique list, refusing to
// add what is there or remove what is not.
func applySorted[T any](list, add, remove []T, compare func(a, b T) int) ([]T, error) {
	out := make([]T, 0, len(list)+len(add))
	i, a, r := 0, 0, 0
	for i < len(list) || a < len(add) {
		for r < len(remove) && (i == len(list) || compare(remove[r], list[i]) < 0) {
			return nil, errNotListed
		}
		switch {
		case i == len(list):
			out = append(out, add[a])
			a++
		case a < len(add) && compare(add[a], list[i]) < 0:
			out = append(out, add[a])
			a++
		case a < len(add) && compare(add[a], list[i]) == 0:
			return nil, errListed
		case r < len(remove) && compare(remove[r], list[i]) == 0:
			i++
			r++
		default:
			out = append(out, list[i])
			i++
		}
	}
	if r < len(remove) {
		return nil, errNotListed
	}
	return out, nil
}

var (
	errListed    = invalid("adds an item that is already there")
	errNotListed = invalid("removes an item that is not there")
)
