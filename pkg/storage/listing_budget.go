package storage

import (
	"errors"

	"github.com/opencontainers/go-digest"
)

const (
	// These bounds count every raw name before syntax filtering, so malformed
	// or unrelated metadata cannot force unbounded pagination or parsing.
	maxRawListingBytes = 32 << 20
	// Bound even very short names to 4 MiB of string headers on 64-bit
	// systems. Allow 16 MiB per result at 128 bytes per SHA-384 address
	// (103 bytes plus the string header and allocation rounding).
	maxRawListingEntries = (4 << 20) / 16
	maxDiscoveryRefs     = (16 << 20) / 128
)

// MaxDiscoveryRefs is the hard reference limit for one discovery operation.
// A zero result means kind is unknown.
func MaxDiscoveryRefs(kind Kind) int {
	if kind.ArtifactObject() {
		return maxDiscoveryRefs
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
