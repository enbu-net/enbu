package artifact

import (
	"slices"
	"testing"
)

func TestVersionsFiltersByArtifactAndUsesDigestOrder(t *testing.T) {
	t.Parallel()
	var r Register
	for _, n := range []byte{3, 2, 1} {
		if err := r.ApplyVerified(Digest{n}, changes(edit(n%2, nil))); err != nil {
			t.Fatal(err)
		}
	}
	want := []Version{{Commit: Digest{1}, Artifact: ID{1}}, {Commit: Digest{3}, Artifact: ID{1}}}
	if !slices.Equal(r.Versions(ID{1}), want) || len(r.Versions(ID{3})) != 0 {
		t.Fatal(r.Versions(ID{1}))
	}
}
