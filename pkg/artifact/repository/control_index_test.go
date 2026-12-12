package repository

import (
	"errors"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
)

func indexedControl(id, key byte, parents ...artifact.Digest) *VerifiedControl {
	return &VerifiedControl{id: artifact.Digest{id}, control: Control{
		Author: artifact.Digest{8}, Parents: parents,
		Spaces: []Space{{Scope: artifact.ID{1}, Keys: artifact.Digest{key}}},
	}}
}

func TestControlIndexSharesInheritedOriginsAcrossBranches(t *testing.T) {
	t.Parallel()
	root := indexedControl(1, 10)
	left := indexedControl(2, 10, root.id)
	right := indexedControl(3, 10, root.id)
	merged := indexedControl(4, 10, left.id, right.id)
	next := indexedControl(5, 11, merged.id)
	next.control.Spaces = append(next.control.Spaces, Space{Scope: artifact.ID{2}, Keys: artifact.Digest{10}})
	for _, branch := range [][]*VerifiedControl{{left, right}, {right, left}} {
		controls := newControls()
		controls.indexVerified(root)
		for _, v := range branch {
			controls.indexVerified(v)
		}
		if !slices.Equal(controls.Heads(), []artifact.Digest{left.id, right.id}) {
			t.Fatal(controls.Heads())
		}
		controls.indexVerified(merged)
		controls.indexVerified(next)
		if !slices.Equal(controls.Heads(), []artifact.Digest{next.id}) {
			t.Fatal(controls.Heads())
		}
		for _, tc := range []struct {
			scope, key byte
			want       *VerifiedControl
		}{
			{1, 10, root}, {1, 11, next}, {2, 10, next},
		} {
			origin, err := controls.epochOrigin(artifact.ID{tc.scope}, artifact.Digest{tc.key})
			if err != nil || origin != tc.want {
				t.Fatal(tc.scope, tc.key, err)
			}
		}
	}
}

func TestControlIndexRejectsAmbiguousEpoch(t *testing.T) {
	t.Parallel()
	controls := newControls()
	controls.indexVerified(indexedControl(1, 10))
	controls.indexVerified(indexedControl(2, 11, artifact.Digest{1}))
	controls.indexVerified(indexedControl(3, 10, artifact.Digest{2}))
	controls.indexVerified(indexedControl(4, 10, artifact.Digest{3}))
	for _, key := range []artifact.Digest{{10}, {12}} {
		if _, err := controls.epochOrigin(artifact.ID{1}, key); !errors.Is(err, artifact.ErrAuthority) {
			t.Fatal(key, err)
		}
	}
	if origin, err := controls.epochOrigin(artifact.ID{1}, artifact.Digest{11}); err != nil || origin.id != (artifact.Digest{2}) {
		t.Fatal(err)
	}
}

func TestControlIndexBindsGrantToSingleParentAndAuthor(t *testing.T) {
	t.Parallel()
	controls := newControls()
	root := indexedControl(1, 10)
	left := indexedControl(2, 10, root.id)
	right := indexedControl(3, 10, root.id)
	merged := indexedControl(4, 10, left.id, right.id)
	left.control.Grants = []artifact.Digest{{1}, {3}, {5}}
	merged.control.Grants = []artifact.Digest{{6}}
	for _, v := range []*VerifiedControl{root, left, right, merged} {
		controls.indexVerified(v)
	}
	grant := historyGrant{Control: root.id, Author: left.control.Author}
	if !controls.approvedGrant(artifact.Digest{3}, &grant) || controls.approvedGrant(artifact.Digest{4}, &grant) {
		t.Fatal("wrong grant selection")
	}
	grant.Author = artifact.Digest{9}
	if controls.approvedGrant(artifact.Digest{3}, &grant) {
		t.Fatal("accepted a different author")
	}
	grant.Author = merged.control.Author
	grant.Control = left.id
	if controls.approvedGrant(artifact.Digest{6}, &grant) {
		t.Fatal("accepted a merge as a grant approval")
	}
}

func TestControlLookupUsesExactSortedID(t *testing.T) {
	t.Parallel()
	var c Control
	for _, n := range []byte{2, 4, 6} {
		c.Spaces = append(c.Spaces, Space{Scope: artifact.ID{n}})
		c.Members = append(c.Members, Principal{Device: artifact.Digest{n}})
	}
	for _, n := range []byte{1, 3, 5, 7} {
		if c.principal(artifact.Digest{n}) != nil || c.space(artifact.ID{n}) != nil {
			t.Fatal("matched a different ID", n)
		}
	}
	for i, n := range []byte{2, 4, 6} {
		if c.principal(artifact.Digest{n}) != &c.Members[i] || c.space(artifact.ID{n}) != &c.Spaces[i] {
			t.Fatal("missing exact ID", n)
		}
	}
}
