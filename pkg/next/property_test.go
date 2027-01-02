package next

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	wire "github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"pgregory.net/rapid"
)

func TestPropertySiblingLines(t *testing.T) {
	t.Parallel()
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(1, 60).Draw(t, "length")
		sep := rapid.SampledFrom([]string{"\r\n", "\n"}).Draw(t, "newline")
		var base, left, right, expect strings.Builder
		overlap := false
		for i := range n {
			original := fmt.Sprintf("行 %d%s", i, sep)
			a, b, want := original, original, original
			x, y := "L"+original, "R"+original
			switch rapid.IntRange(0, 4).Draw(t, "side") {
			case 1:
				a, want = x, x
			case 2:
				b, want = y, y
			case 3:
				a, b, want = x, x, x
			case 4:
				a, b, overlap = x, y, true
			}
			base.WriteString(original)
			left.WriteString(a)
			right.WriteString(b)
			expect.WriteString(want)
		}
		a, b, c := []byte(base.String()), []byte(left.String()), []byte(right.String())
		got, err := combine(a, b, c)
		other, err2 := combine(a, c, b)
		if (err != nil) != overlap || !errors.Is(err, err2) || !bytes.Equal(got, other) || !overlap && string(got) != expect.String() {
			t.Fatal("line lost or overlapping edit accepted")
		}
	})
}

func TestPropertyMergeSymmetric(t *testing.T) {
	t.Parallel()
	rapid.Check(t, func(t *rapid.T) {
		words := rapid.SliceOfN(rapid.SampledFrom([]string{"猫", "x", "", "y", "z"}), 0, 25)
		draw := func(label string) []byte { return []byte(strings.Join(words.Draw(t, label), "\n")) }
		base, a, b := draw("base"), draw("left"), draw("right")
		one, err := combine(base, a, b)
		two, other := combine(base, b, a)
		if !errors.Is(err, other) || !bytes.Equal(one, two) {
			t.Fatal("order matters")
		}
		same, err := combine(base, a, a)
		if err != nil || !bytes.Equal(same, a) {
			t.Fatal("merge not idempotent")
		}
		kept, err := combine(base, base, b)
		if err != nil || !bytes.Equal(kept, b) {
			t.Fatal("lost unchanged side")
		}
	})
}

// The independent oracle subtracts all observed IDs from the output
// set. Random forests include deletion, branching and reordering.
func TestPropertyDeliveryDAG(t *testing.T) {
	t.Parallel()
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(2, 50).Draw(t, "nodes")
		s := Scope{1}
		const name = "story"
		id := fileID(s, name)
		author := DeviceID{2}
		want := map[wire.VersionID]bool{}
		versions := make([]wire.VersionID, n)
		xs := make([]*change, n)
		for i := range n {
			versions[i] = wire.VersionID{Artifact: id, Commit: wire.StatementID{byte(i + 1)}}
			edit := wire.Edit{Artifact: id, Value: material(name)}
			if i != 0 {
				parent := versions[rapid.IntRange(0, i-1).Draw(t, "parent")]
				edit.Observed = []wire.VersionID{parent}
				delete(want, parent)
				if rapid.Bool().Draw(t, "deleted") {
					edit.Value = nil
				}
			}
			want[versions[i]] = edit.Value == nil
			xs[i] = &change{author: author, id: versions[i].Commit, edits: []wire.Edit{edit}}
			j := rapid.IntRange(0, i).Draw(t, "place")
			xs[i], xs[j] = xs[j], xs[i]
		}
		v := emptyView(s)
		defer v.close()
		v.members[author] = &member{Role: Writer}
		v.replay(xs)
		keys := v.heads(name)
		if len(keys) != len(want) || !slices.IsSortedFunc(keys, order) || v.invalid+v.pending != 0 {
			t.Fatal("lost graph")
		}
		for _, k := range keys {
			deleted, ok := want[k]
			if !ok || deleted != (v.live[k].Value == nil) {
				t.Fatal("wrong survivor")
			}
		}
	})
}

func TestPropertyByteExactPartRange(t *testing.T) {
	t.Parallel()
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.Uint64().Draw(t, "length")
		parts := partCount(n)
		if n == 0 {
			if parts != 0 {
				t.Fatal("nonempty")
			}
			return
		}
		if parts == 0 || (parts-1)*ChunkSize >= n || n-(parts-1)*ChunkSize > ChunkSize {
			t.Fatal("overflow")
		}
		s := Scope{4}
		base := prefix(s, ID{1})
		key, last, err := target(s, part(base, parts), parts-1)
		if err != nil || key != part(base, parts-1) || !last {
			t.Fatal("incorrect last key")
		}
		if _, _, err := target(s, part(base, parts), parts); err == nil {
			t.Fatal("range overrun")
		}
	})
}

// Enumerate the entire input alphabet of spec/next/runtime/reconcile.qnt.
// In the abstract model zero means unchanged. Use distinct actual lines
// to ensure the implementation has to retain the second writer's change.
func TestReconcileFiniteDomain(t *testing.T) {
	t.Parallel()
	for left := range 3 {
		for right := range 3 {
			a := fmt.Appendf(nil, "first=%d\nsecond=0\n", left)
			b := fmt.Appendf(nil, "first=%d\nsecond=1\n", right)
			for range 2 {
				out, err := combine([]byte("first=0\nsecond=0\n"), a, b)
				if left != 0 && right != 0 && left != right {
					if !errors.Is(err, ErrConflict) || out != nil {
						t.Fatal("overlap accepted", left, right)
					}
				} else if err != nil || string(out) != fmt.Sprintf("first=%d\nsecond=1\n", max(left, right)) {
					t.Fatal("refinement mismatch", left, right, err, string(out))
				}
				a, b = b, a
			}
		}
	}
}

func TestPropertyOfflineReview(t *testing.T) {
	t.Parallel()
	rapid.Check(t, func(t *rapid.T) {
		lines := rapid.SliceOfN(rapid.SampledFrom([]string{"A", "B", "X", "時刻", ""}), 0, 16)
		pick := func(key string) []byte { return []byte(strings.Join(lines.Draw(t, key), "\n")) }
		b := &copyBase{Text: pick("base"), Key: ID{1}, Version: ID{2}}
		l, r := pick("local"), pick("remote")
		e := Edit{Anchor: ID{1}, Expected: "seen"}
		actual := b.compare(e, l, r)
		if actual.Decision != "merge" {
			if actual.Review != (ID{}) || len(actual.Text) != 0 {
				t.Fatal("non-proposal accepted")
			}
			return
		}
		if bytes.Equal(actual.Text, r) || bytes.Equal(l, b.Text) || bytes.Equal(l, r) || actual.Review == (ID{}) {
			t.Fatal("redundant or unsigned review")
		}
		digest := actual.Review
		if b.compare(e, l, r).Review != digest {
			t.Fatal("unstable review")
		}
		switch rapid.IntRange(0, 4).Draw(t, "changed") {
		case 0:
			e.Anchor[0]++
		case 1:
			e.Expected = "new"
		case 2:
			b.Version[0]++
		case 3:
			b.Key[0]++
		case 4:
			l = append(l, '!')
		}
		if b.compare(e, l, r).Review == digest {
			t.Fatal("stale approval")
		}
	})
}
