package repository

import (
	"cmp"
	"maps"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/storage"
)

// Verification normally checks every material dependency. A preview checks
// metadata only. When a caller requests a plan, add only authenticated links
// traversed for that plan, never a by-product of unrelated Store reads.
type verification struct {
	metadataOnly bool
	objects      objectSet
}

// The caller discards the set unless the complete verification succeeds.
type objectSet map[RetiredObject]bool

func (s objectSet) add(k storage.Kind, id artifact.Digest) {
	if s != nil {
		s[RetiredObject{Kind: k, ID: id}] = true
	}
}

func (s objectSet) sorted() []RetiredObject {
	return slices.SortedFunc(maps.Keys(s), compareObjects)
}

func compareObjects(a, b RetiredObject) int {
	if order := cmp.Compare(a.Kind, b.Kind); order != 0 {
		return order
	}
	return artifact.CompareDigest(a.ID, b.ID)
}
