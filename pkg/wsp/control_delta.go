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
}

// diffControl is the body that turns base into c. base is nil for a genesis.
// Both must be canonical.
func diffControl(base *Control, c Control) controlBody {
	b := controlBody{Workspace: c.Workspace, Parents: c.Parents, Height: c.Height, Author: c.Author}
	var from Control
	if base != nil {
		from = *base
	}
	was := make(map[signing.DeviceID]Principal, len(from.Principals))
	for _, p := range from.Principals {
		was[p.ID] = p
	}
	now := make(map[signing.DeviceID]bool, len(c.Principals))
	for _, p := range c.Principals {
		now[p.ID] = true
		if old, ok := was[p.ID]; !ok || !samePrincipal(old, p) {
			b.Put = append(b.Put, p)
		}
	}
	for _, p := range from.Principals {
		if !now[p.ID] {
			b.Drop = append(b.Drop, p.ID)
		}
	}
	b.Bind, b.Unbind = diffSorted(from.Bindings, c.Bindings, compareBindings)
	wasEnv := make(map[string]Env, len(from.Envs))
	for _, e := range from.Envs {
		wasEnv[e.Resource] = e
	}
	nowEnv := make(map[string]bool, len(c.Envs))
	for _, e := range c.Envs {
		nowEnv[e.Resource] = true
		if old, ok := wasEnv[e.Resource]; !ok || !sameEnv(old, e) {
			b.PutEnvs = append(b.PutEnvs, e)
		}
	}
	for _, e := range from.Envs {
		if !nowEnv[e.Resource] {
			b.DropEnvs = append(b.DropEnvs, e.Resource)
		}
	}
	wasSet := make(map[string][]digest.Digest, len(from.Compactions))
	for _, set := range from.Compactions {
		wasSet[set.Resource] = set.Records
	}
	nowSet := make(map[string]bool, len(c.Compactions))
	for _, set := range c.Compactions {
		nowSet[set.Resource] = true
		if old, ok := wasSet[set.Resource]; !ok || !slices.Equal(old, set.Records) {
			b.PutCompactions = append(b.PutCompactions, set)
		}
	}
	for _, set := range from.Compactions {
		if !nowSet[set.Resource] {
			b.DropCompactions = append(b.DropCompactions, set.Resource)
		}
	}
	if base == nil || !bytes.Equal(from.Policy, c.Policy) {
		b.Policy = c.Policy
	}
	b.Takeovers = c.Takeovers
	b.Kept = c.Kept
	if base == nil || from.Storage != c.Storage {
		b.Storage = c.Storage
		b.ClearStorage = base != nil && c.Storage == ""
	}
	return b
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
func applyControl(base *Control, b controlBody) (Control, error) {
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
	c := Control{Workspace: b.Workspace, Parents: b.Parents, Height: b.Height, Author: b.Author, Policy: from.Policy, Storage: from.Storage}

	principals := make(map[signing.DeviceID]Principal, len(from.Principals)+len(b.Put))
	for _, p := range from.Principals {
		principals[p.ID] = p
	}
	for _, id := range b.Drop {
		if _, ok := principals[id]; !ok {
			return Control{}, invalid("control drops %s, which is not a principal", id)
		}
		delete(principals, id)
	}
	for _, p := range b.Put {
		if old, ok := principals[p.ID]; ok && samePrincipal(old, p) {
			return Control{}, invalid("control puts principal %s unchanged", p.ID)
		}
		if slices.Contains(b.Drop, p.ID) {
			return Control{}, invalid("control both drops and puts %s", p.ID)
		}
		if err := validatePrincipal(p); err != nil {
			return Control{}, err
		}
		principals[p.ID] = p
	}
	c.Principals = make([]Principal, 0, len(principals))
	for _, p := range principals {
		c.Principals = append(c.Principals, p)
	}
	slices.SortFunc(c.Principals, comparePrincipals)

	bindings, err := applySorted(from.Bindings, b.Bind, b.Unbind, compareBindings)
	if err != nil {
		return Control{}, invalid("role bindings: %v", err)
	}
	c.Bindings = bindings

	envs := make(map[string]Env, len(from.Envs)+len(b.PutEnvs))
	for _, e := range from.Envs {
		envs[e.Resource] = e
	}
	for _, r := range b.DropEnvs {
		if _, ok := envs[r]; !ok {
			return Control{}, invalid("control drops environment %s, which it does not list", r)
		}
		delete(envs, r)
	}
	for _, e := range b.PutEnvs {
		if old, ok := envs[e.Resource]; ok && sameEnv(old, e) {
			return Control{}, invalid("control puts environment %s unchanged", e.Resource)
		}
		if slices.Contains(b.DropEnvs, e.Resource) {
			return Control{}, invalid("control both drops and puts environment %s", e.Resource)
		}
		envs[e.Resource] = e
	}
	for _, e := range envs {
		c.Envs = append(c.Envs, e)
	}
	slices.SortFunc(c.Envs, compareEnvs)

	sets := make(map[string]CompactionSet, len(from.Compactions)+len(b.PutCompactions))
	for _, set := range from.Compactions {
		sets[set.Resource] = set
	}
	for _, r := range b.DropCompactions {
		if _, ok := sets[r]; !ok {
			return Control{}, invalid("control drops compactions of %s, which it does not list", r)
		}
		delete(sets, r)
	}
	for _, set := range b.PutCompactions {
		if old, ok := sets[set.Resource]; ok && slices.Equal(old.Records, set.Records) {
			return Control{}, invalid("control puts compactions of %s unchanged", set.Resource)
		}
		if slices.Contains(b.DropCompactions, set.Resource) {
			return Control{}, invalid("control both drops and puts compactions of %s", set.Resource)
		}
		sets[set.Resource] = set
	}
	for _, set := range sets {
		c.Compactions = append(c.Compactions, set)
	}
	slices.SortFunc(c.Compactions, compareCompactionSets)

	if b.Policy != nil {
		if base != nil && bytes.Equal(b.Policy, from.Policy) {
			return Control{}, invalid("control names its unchanged policy")
		}
		c.Policy = b.Policy
	}
	if b.Storage != "" {
		if base != nil && b.Storage == from.Storage {
			return Control{}, invalid("control names its unchanged storage")
		}
		c.Storage = b.Storage
	}
	if b.ClearStorage {
		if base == nil || b.Storage != "" || from.Storage == "" {
			return Control{}, invalid("control clears storage it does not name")
		}
		c.Storage = ""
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
