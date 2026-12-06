package protocol

import (
	"fmt"
	"slices"
	"testing"

	"pgregory.net/rapid"
)

// An extension adds its readers to the key only when a device that reads the
// key signed it: any member can sign one, and an extension from a device that
// does not know the key wraps nothing usable, so writers must not count its
// readers as served. Its author may still hold the key some other way, so it
// counts among the key's holders, though not its readers.
func TestExtensionFromANonReaderAddsNobody(t *testing.T) {
	t.Parallel()
	bundles := map[string]Bundle{
		"base":        {ID: "base", Readers: []string{"alice"}, Author: "alice"},
		"by-reader":   {ID: "by-reader", Extends: "base", Readers: []string{"bob"}, Author: "alice"},
		"by-stranger": {ID: "by-stranger", Extends: "by-reader", Readers: []string{"carol"}, Author: "carol"},
		"orphan":      {ID: "orphan", Extends: "missing", Readers: []string{"carol"}, Author: "alice"},
	}
	for _, tc := range []struct {
		id       string
		want     []string
		holders  []string
		complete bool
	}{
		{"base", []string{"alice"}, []string{"alice"}, true},
		{"by-reader", []string{"alice", "bob"}, []string{"alice", "bob"}, true},
		{"by-stranger", []string{"alice", "bob"}, []string{"alice", "bob", "carol"}, true},
		{"orphan", nil, nil, false},
	} {
		got, complete := EffectiveReaders(bundles, tc.id)
		if !slices.Equal(got, tc.want) || complete != tc.complete {
			t.Errorf("%s: readers %v (complete %v), want %v (%v)", tc.id, got, complete, tc.want, tc.complete)
		}
		if holders, _ := KeyHolders(bundles, tc.id); !slices.Equal(holders, tc.holders) {
			t.Errorf("%s: holders %v, want %v", tc.id, holders, tc.holders)
		}
	}
}

func TestPlanKeys(t *testing.T) {
	t.Parallel()
	head := func(readers ...string) map[string]Bundle {
		return map[string]Bundle{"h": {ID: "h", Readers: readers, Author: "alice", AuthorCurrent: true}}
	}
	opens := map[string]bool{"h": true}
	for _, tc := range []struct {
		name string
		in   KeyInput
		want KeyPlan
	}{
		{"same readers", KeyInput{Readers: []string{"alice", "bob"}, Heads: []string{"h"}, Bundles: head("alice", "bob"), Opens: opens},
			KeyPlan{Choice: KeyReuse, Base: "h"}},
		{"a reader added", KeyInput{Readers: []string{"alice", "bob"}, Heads: []string{"h"}, Bundles: head("alice"), Opens: opens},
			KeyPlan{Choice: KeyExtend, Base: "h", Added: []string{"bob"}}},
		{"a reader removed", KeyInput{Readers: []string{"alice"}, Heads: []string{"h"}, Bundles: head("alice", "bob"), Opens: opens},
			KeyPlan{Choice: KeyRotate}},
		{"one added, one removed", KeyInput{Readers: []string{"alice", "carol"}, Heads: []string{"h"}, Bundles: head("alice", "bob"), Opens: opens},
			KeyPlan{Choice: KeyRotate}},
		{"no key yet", KeyInput{Readers: []string{"alice"}, Bundles: map[string]Bundle{}},
			KeyPlan{Choice: KeyRotate}},
		{"head this device cannot open", KeyInput{Readers: []string{"alice", "bob"}, Heads: []string{"h"}, Bundles: head("alice", "bob"), Opens: map[string]bool{}},
			KeyPlan{Choice: KeyRotate}},
		// carol was added by an extension, lost env.read but stayed a member,
		// and extended the base she is not counted a reader of for nobody
		// (spec/keys_test.qnt removedReaderExtensionIsNotReusedTest). Reusing
		// that head would let her read what alice writes now.
		{"extension by a reader removed since", KeyInput{Readers: []string{"alice"}, Heads: []string{"carols", "h"},
			Bundles: map[string]Bundle{
				"base":   {ID: "base", Readers: []string{"alice"}, Author: "alice", AuthorCurrent: true},
				"h":      {ID: "h", Extends: "base", Readers: []string{"carol"}, Author: "alice", AuthorCurrent: true},
				"carols": {ID: "carols", Extends: "base", Author: "carol", AuthorCurrent: true},
			}, Opens: map[string]bool{"carols": true, "h": true}},
			KeyPlan{Choice: KeyRotate}},
		// carol signed an extension listing herself before she could read,
		// with no usable wrap. Now that she reads, she holds no key: the head
		// is extended for her rather than reused.
		{"extension by a reader added since", KeyInput{Readers: []string{"alice", "carol"}, Heads: []string{"carols"},
			Bundles: map[string]Bundle{
				"base":   {ID: "base", Readers: []string{"alice"}, Author: "alice", AuthorCurrent: true},
				"carols": {ID: "carols", Extends: "base", Readers: []string{"carol"}, Author: "carol", AuthorCurrent: true},
			}, Opens: map[string]bool{"carols": true}},
			KeyPlan{Choice: KeyExtend, Base: "carols", Added: []string{"carol"}}},
		{"author no longer a member", KeyInput{Readers: []string{"alice"}, Heads: []string{"h"},
			Bundles: map[string]Bundle{"h": {ID: "h", Readers: []string{"alice"}, Author: "mallory"}}, Opens: opens},
			KeyPlan{Choice: KeyRotate}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := PlanKeys(tc.in); fmt.Sprint(got) != fmt.Sprint(tc.want) {
				t.Fatalf("PlanKeys = %+v, want %+v", got, tc.want)
			}
		})
	}
}

var devices = []string{"d0", "d1", "d2", "d3", "d4"}

func deviceSet(t *rapid.T, label string) []string {
	set := rapid.SliceOfDistinct(rapid.SampledFrom(devices), rapid.ID).Draw(t, label)
	slices.Sort(set)
	return set
}

// keyInput draws a resource's bundles: keys of their own and extensions of
// earlier bundles (or of one this device does not hold), some of them heads.
func keyInput(t *rapid.T) KeyInput {
	in := KeyInput{Readers: deviceSet(t, "readers"), Bundles: map[string]Bundle{}, Opens: map[string]bool{}}
	n := rapid.IntRange(0, 6).Draw(t, "bundles")
	for i := range n {
		b := Bundle{ID: fmt.Sprintf("b%d", i), Readers: deviceSet(t, "bundle readers"),
			Author: rapid.SampledFrom(devices).Draw(t, "author"), AuthorCurrent: rapid.Bool().Draw(t, "current")}
		if i > 0 && rapid.Bool().Draw(t, "extension") {
			b.Extends = fmt.Sprintf("b%d", rapid.IntRange(0, i).Draw(t, "base")) // b{i} itself: not held yet
		}
		in.Bundles[b.ID] = b
		if rapid.Bool().Draw(t, "head") {
			in.Heads = append(in.Heads, b.ID)
			in.Opens[b.ID] = rapid.Bool().Draw(t, "opens")
		}
	}
	return in
}

// wrappedFor follows the extension chain the slow way: the readers a device
// that holds every key would find wrapped.
func wrappedFor(bundles map[string]Bundle, id string, depth int) ([]string, bool) {
	b, ok := bundles[id]
	if !ok || depth > len(bundles) {
		return nil, false
	}
	if b.Extends == "" {
		return b.Readers, true
	}
	base, ok := wrappedFor(bundles, b.Extends, depth+1)
	if !ok {
		return nil, false
	}
	if slices.Contains(base, b.Author) {
		return union(base, b.Readers), true
	}
	return base, true
}

// mayHold adds, the slow way, the author of every extension along the chain.
func mayHold(bundles map[string]Bundle, id string) []string {
	readers, _ := wrappedFor(bundles, id, 0)
	for depth := 0; depth <= len(bundles); depth++ {
		b, ok := bundles[id]
		if !ok || b.Extends == "" {
			break
		}
		readers = union(readers, []string{b.Author})
		id = b.Extends
	}
	return readers
}

func TestEffectiveReadersProperties(t *testing.T) {
	t.Parallel()
	rapid.Check(t, func(t *rapid.T) {
		in := keyInput(t)
		for id := range in.Bundles {
			got, complete := EffectiveReaders(in.Bundles, id)
			want, ok := wrappedFor(in.Bundles, id, 0)
			if complete != ok || complete && !slices.Equal(got, want) {
				t.Fatalf("%s: %v (%v), want %v (%v)", id, got, complete, want, ok)
			}
			// Every author along the chain may hold the key; an author who
			// reads the base key is a reader already.
			if holders, _ := KeyHolders(in.Bundles, id); complete && !slices.Equal(holders, mayHold(in.Bundles, id)) {
				t.Fatalf("%s: holders %v, want %v", id, holders, mayHold(in.Bundles, id))
			}
			if !slices.IsSorted(got) || len(slices.Compact(slices.Clone(got))) != len(got) {
				t.Fatalf("%s: readers %v are not sorted and distinct", id, got)
			}
		}
	})
}

func TestPlanKeysProperties(t *testing.T) {
	t.Parallel()
	rapid.Check(t, func(t *rapid.T) {
		in := keyInput(t)
		plan := PlanKeys(in)
		if plan.Choice == KeyRotate {
			// Rotating is always safe; it must not happen while a head
			// this device opens is already right.
			for _, h := range in.Heads {
				if in.current(h) && in.Opens[h] {
					t.Fatalf("rotated although head %s is current", h)
				}
			}
			return
		}
		// Keeping a key: it must be a head this device opens, from a
		// current member, and afterwards be wrapped for exactly the readers,
		// so no device that lost access keeps reaching new writes.
		base, ok := in.Bundles[plan.Base]
		if !ok || !slices.Contains(in.Heads, plan.Base) || !in.Opens[plan.Base] || !base.AuthorCurrent {
			t.Fatalf("kept %q, which is not a current head this device opens", plan.Base)
		}
		wrapped, complete := EffectiveReaders(in.Bundles, plan.Base)
		if !complete {
			t.Fatalf("kept %q without knowing who reads it", plan.Base)
		}
		after := union(wrapped, plan.Added)
		if !slices.Equal(after, in.Readers) {
			t.Fatalf("kept %q wrapped for %v, readers are %v", plan.Base, after, in.Readers)
		}
		if plan.Choice == KeyReuse && (len(plan.Added) > 0 || !KeysCurrent(in)) {
			t.Fatalf("reused %q with additions %v", plan.Base, plan.Added)
		}
		if plan.Choice == KeyExtend && (len(in.Heads) != 1 || len(plan.Added) == 0 || len(Missing(wrapped, plan.Added)) != len(plan.Added)) {
			t.Fatalf("extended %q for %v", plan.Base, plan.Added)
		}
	})
}
