package artifact

import (
	"bytes"
	"slices"
	"testing"
)

func TestMergeModes(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		mode, base, left, right, want string
		ok                            bool
	}{
		{Opaque, "a", "b", "c", "", false},
		{Opaque, "a", "a", "c", "c", true},
		{Text, "a\nb\n", "A\nb\n", "a\nB\n", "A\nB\n", true},
		{Dotenv, "# note\r\nA='a'\r\nB=2", " # note\r\nA=\"x\"\r\nB=2", "# note\r\nA='a'\r\nB=\"3\"", " # note\r\nA=\"x\"\r\nB=\"3\"", true},
		{Dotenv, "A=a\n", "A='a'\n", "A=\"a\"\n", "", false},
		{Dotenv, "A=a\n", "A='a'\nA=b\n", "A=c\n", "", false},
	} {
		base := inline([]byte(tc.base))
		left, right := inline([]byte(tc.left)), inline([]byte(tc.right))
		base.Metadata.Mode, left.Metadata.Mode, right.Metadata.Mode = tc.mode, tc.mode, tc.mode
		left.Metadata.Name = "renamed"
		right.Metadata.MediaType = "text/example"
		l, r := edit(4, left, 1), edit(4, right, 1)
		lv, rv := Version{Commit: Digest{2}, Artifact: ID{4}}, Version{Commit: Digest{3}, Artifact: ID{4}}
		for _, cs := range [][]MergeCandidate{{{lv, &l}, {rv, &r}}, {{rv, &r}, {lv, &l}}} {
			got, ok := PreviewMerge(l.Observed[0], base, cs)
			if ok != tc.ok {
				t.Fatalf("%s, %q: mergeable = %v", tc.mode, tc.base, ok)
			}
			if !ok {
				continue
			}
			if !bytes.Equal(*got.Value.Material.Inline, []byte(tc.want)) || got.Value.Metadata.Name != "renamed" || got.Value.Metadata.MediaType != "text/example" || !slices.Equal(got.Observed, []Version{lv, rv}) {
				t.Fatalf("%s merge = %+v", tc.mode, got)
			}
		}
	}
}

func TestMergeRejectsUnrelatedBasesAndDeletes(t *testing.T) {
	t.Parallel()
	val := inline([]byte("same"))
	l, r := edit(1, val, 1), edit(1, val, 2)
	a, b := MergeCandidate{Version{Commit: Digest{3}, Artifact: ID{1}}, &l}, MergeCandidate{Version{Commit: Digest{4}, Artifact: ID{1}}, &r}
	base := l.Observed[0]
	reject := func(cs ...MergeCandidate) {
		t.Helper()
		if _, ok := PreviewMerge(base, val, cs); ok {
			t.Fatal("unexpected resolution")
		}
	}
	reject(a, b)
	r.Observed = l.Observed
	reject(a, b, b)
	reject(a, a)
	r.Value = nil
	reject(a, b)
}
