package protocol

import "slices"

// Bundle is what the key decisions know of one key bundle of a resource.
type Bundle struct {
	ID string
	// Extends names the bundle whose key this one wraps for more readers;
	// empty for a bundle with a key of its own.
	Extends string
	// Readers are the devices this bundle itself wraps its key for, sorted.
	Readers []string
	Author  string
	// AuthorCurrent says the author is a member whose membership has not
	// broken since the Control the bundle names. Only heads need it.
	AuthorCurrent bool
}

// EffectiveReaders lists, sorted, the devices the key of bundle id is wrapped
// for: its own readers and, for an extension, those of the bundles it
// extends. Only a device that reads the key can hand it on: any member can
// sign an extension, so one whose author does not read the base key adds
// nobody. complete is false when the chain reaches a bundle not in bundles
// (or loops); the readers found so far are then only a lower bound.
func EffectiveReaders(bundles map[string]Bundle, id string) (readers []string, complete bool) {
	readers, _, complete = keyReach(bundles, id)
	return readers, complete
}

// KeyHolders lists, sorted, the devices that may hold the key of bundle id:
// its effective readers and the author of every extension whose author does
// not read the base key. Such an author wraps nobody, yet may hold the key
// some other way (a reader added by another extension of the same base and
// removed since); a head that left it out would look wrapped for exactly the
// readers, and a write reusing it would reach a device that lost access.
func KeyHolders(bundles map[string]Bundle, id string) (holders []string, complete bool) {
	_, holders, complete = keyReach(bundles, id)
	return holders, complete
}

func keyReach(bundles map[string]Bundle, id string) (readers, holders []string, complete bool) {
	seen := map[string]bool{}
	var chain []Bundle
	for {
		b, ok := bundles[id]
		if !ok || seen[id] {
			return nil, nil, false
		}
		seen[id] = true
		chain = append(chain, b)
		if b.Extends == "" {
			break
		}
		id = b.Extends
	}
	// Walk back up from the bundle with a key of its own.
	readers = slices.Clone(chain[len(chain)-1].Readers)
	holders = readers
	for i := len(chain) - 2; i >= 0; i-- {
		ext := chain[i]
		if _, reads := slices.BinarySearch(readers, ext.Author); reads {
			readers = union(readers, ext.Readers)
			holders = union(holders, ext.Readers)
		} else {
			holders = union(holders, []string{ext.Author})
		}
	}
	return readers, holders, true
}

// KeyChoice is how a write gets the key it seals with.
type KeyChoice int

const (
	// KeyReuse seals with the key of Base as it is.
	KeyReuse KeyChoice = iota + 1
	// KeyExtend publishes an extension of Base that wraps its key for Added.
	KeyExtend
	// KeyRotate publishes a new key for the readers, chaining every head the
	// device can open.
	KeyRotate
)

// KeyPlan is the answer of PlanKeys.
type KeyPlan struct {
	Choice KeyChoice
	Base   string
	Added  []string // sorted; KeyExtend only
}

// KeyInput is what PlanKeys and KeysCurrent decide on for one resource.
type KeyInput struct {
	// Readers are the devices the current policy lets read the resource,
	// sorted.
	Readers []string
	// Heads are the head bundles of the resource, sorted.
	Heads []string
	// Bundles holds every bundle of the resource this device knows.
	Bundles map[string]Bundle
	// Opens holds the heads whose key this device has.
	Opens map[string]bool
}

// current reports whether head is wrapped for exactly the readers by a
// current member, and nobody else may hold its key.
func (in KeyInput) current(head string) bool {
	ids, complete := EffectiveReaders(in.Bundles, head)
	return complete && in.Bundles[head].AuthorCurrent && slices.Equal(ids, in.Readers) && in.onlyReaders(head)
}

// onlyReaders reports whether every device that may hold the key of head is a
// reader.
func (in KeyInput) onlyReaders(head string) bool {
	holders, complete := KeyHolders(in.Bundles, head)
	return complete && len(Missing(in.Readers, holders)) == 0
}

// KeysCurrent reports whether a head of the resource is wrapped for exactly
// the readers by a current member, so a write need not replace the key. A
// resource without a key has nothing to replace.
func KeysCurrent(in KeyInput) bool {
	return len(in.Heads) == 0 || slices.ContainsFunc(in.Heads, in.current)
}

// PlanKeys decides how a write of the resource gets its key. It reuses a
// head wrapped for exactly the readers by a current member; when readers were
// only added since the one head, it extends that head for them; otherwise it
// rotates, so a device that lost access reaches nothing written from now on.
func PlanKeys(in KeyInput) KeyPlan {
	for _, h := range in.Heads {
		if in.current(h) && in.Opens[h] {
			return KeyPlan{Choice: KeyReuse, Base: h}
		}
	}
	if len(in.Heads) == 1 {
		h := in.Heads[0]
		ids, complete := EffectiveReaders(in.Bundles, h)
		if added := Missing(ids, in.Readers); complete && in.Bundles[h].AuthorCurrent && in.Opens[h] &&
			len(added) > 0 && in.onlyReaders(h) {
			return KeyPlan{Choice: KeyExtend, Base: h, Added: added}
		}
	}
	return KeyPlan{Choice: KeyRotate}
}

// Missing returns, sorted, the members of want that have lacks. Both are
// sorted.
func Missing(have, want []string) []string {
	var out []string
	for _, id := range want {
		if _, ok := slices.BinarySearch(have, id); !ok {
			out = append(out, id)
		}
	}
	return out
}

func union(a, b []string) []string {
	out := slices.Concat(a, b)
	slices.Sort(out)
	return slices.Compact(out)
}
