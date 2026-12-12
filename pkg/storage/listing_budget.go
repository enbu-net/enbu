package storage

import (
	"errors"

	"github.com/opencontainers/go-digest"
)

const (
	// These bounds count every raw name before syntax filtering, so malformed
	// or unrelated metadata cannot force unbounded pagination or parsing.
	maxRawListingEntries = 100000
	maxRawListingBytes   = 32 << 20
)

// MaxDiscoveryRefs is the hard reference limit for one discovery operation.
// A zero result means kind is unknown.
func MaxDiscoveryRefs(kind Kind) int {
	if kind.ArtifactObject() {
		return 20000
	}
	return 0
}

type ListingBudget struct {
	entries int
	bytes   int
}

func (b *ListingBudget) Add(name string) error {
	if b.entries >= maxRawListingEntries || len(name) > maxRawListingBytes-b.bytes {
		return ErrDiscoveryLimit
	}
	b.entries++
	b.bytes += len(name)
	return nil
}

func AppendDiscoveryRef(revs []digest.Digest, kind Kind, rev digest.Digest) ([]digest.Digest, error) {
	if len(revs) >= MaxDiscoveryRefs(kind) {
		return nil, ErrDiscoveryLimit
	}
	return append(revs, rev), nil
}

var ErrDiscoveryLimit = errors.New("storage metadata listing exceeds the safety budget")
