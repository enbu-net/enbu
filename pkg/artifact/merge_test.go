package artifact

import (
	"bytes"
	"crypto/sha512"
	"errors"
	"slices"
	"strings"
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
		{Dotenv, "PORT=8080\n", "PORT=8080\nDEBUG=true\n", "PORT=8080\nHOST=local\n", "PORT=8080\nDEBUG=true\nHOST=local\n", true},
		{Dotenv, "PORT=8080\nDEBUG=true\n", "PORT=9090\nDEBUG=true\n", "PORT=8080\n", "PORT=9090\n", true},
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

func TestMergeUsesPlaintextIdentity(t *testing.T) {
	t.Parallel()
	base := inline([]byte("content"))
	left, right := inline(nil), inline(nil)
	id := base.Material.Identity()
	left.Material = Material{Blob: &BlobReference{Size: id.Size, SHA384: id.Digest, Manifest: Digest{1}}}
	right.Material = Material{Blob: &BlobReference{Size: id.Size, SHA384: id.Digest, Manifest: Digest{2}}}
	a, b := edit(1, left, 1), edit(1, right, 1)
	versions := []MergeCandidate{
		{Version: Version{Commit: Digest{2}, Artifact: ID{1}}, Change: &a},
		{Version: Version{Commit: Digest{3}, Artifact: ID{1}}, Change: &b},
	}
	first, ok := PreviewMerge(a.Observed[0], base, versions)
	if !ok || first.Value.Material.Identity() != id {
		t.Fatal("same material conflicted")
	}
	slices.Reverse(versions)
	second, ok := PreviewMerge(a.Observed[0], base, versions)
	if !ok || *first.Value.Material.Blob != *second.Value.Material.Blob {
		t.Fatal("merge depends on delivery order")
	}
}

func TestMergeViewLoadsExternalMaterial(t *testing.T) {
	t.Parallel()
	prefix := strings.Repeat(" ", MaxInlineBytes+1) + "\n"
	texts := []string{prefix + "a\nb\n", prefix + "A\nb\n", prefix + "a\nB\n"}
	objects := map[Digest][]byte{}
	values := make([]*Artifact, 0, len(texts))
	for _, text := range texts {
		data := []byte(text)
		id := sha512.Sum384(data)
		objects[id] = data
		value := inline(nil)
		value.Metadata.Mode = Text
		value.Material = Material{Blob: &BlobReference{Size: uint64(len(data)), SHA384: id, Manifest: id}}
		values = append(values, value)
	}
	a, b := edit(1, values[1], 1), edit(1, values[2], 1)
	a.Value.Metadata.Tags = []string{"a"}
	b.Value.Metadata.Tags = []string{"b"}
	a.Value.Metadata.Annotations["x"] = "one"
	b.Value.Metadata.Annotations["y"] = "two"
	candidates := []MergeCandidate{
		{Version: Version{Commit: Digest{2}, Artifact: ID{1}}, Change: &a},
		{Version: Version{Commit: Digest{3}, Artifact: ID{1}}, Change: &b},
	}
	load := func(ref *BlobReference) ([]byte, error) { return objects[ref.Manifest], nil }
	got, err := PreviewMergeView(a.Observed[0], values[0], candidates, load)
	if err != nil || got == nil || !bytes.Equal(*got.Material.Inline, []byte(prefix+"A\nB\n")) {
		t.Fatal("external merge", err)
	}
	if !slices.Equal(got.Metadata.Tags, []string{"a", "b"}) || len(got.Metadata.Annotations) != 2 {
		t.Fatal("metadata changes lost")
	}
	delete(objects, values[1].Material.Blob.Manifest)
	if _, err := PreviewMergeView(a.Observed[0], values[0], candidates, load); !errors.Is(err, ErrInvalid) {
		t.Fatal("accepted unavailable bytes", err)
	}
}
