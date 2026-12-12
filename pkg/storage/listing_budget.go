package storage

import (
	"errors"

	"github.com/opencontainers/go-digest"
)

const (
	maxControlRefs    = 10000
	maxStateRefs      = 20000
	maxCompactionRefs = 4096
	maxKeyRefs        = 4096
	maxPackRefs       = 10000

	// These bounds count every raw name before syntax filtering, so malformed
	// or unrelated metadata cannot force unbounded pagination or parsing.
	maxRawListingEntries = 100000
	maxRawListingBytes   = 32 << 20
)

// MaxDiscoveryRefs is the hard reference limit for one discovery operation.
// A zero result means kind is unknown.
func MaxDiscoveryRefs(kind Kind) int {
	switch kind {
	case ArtifactCommit, ArtifactControl, ArtifactKeys, ArtifactGrant, ArtifactCheckpoint,
		ArtifactChanges, ArtifactManifest, ArtifactChunk, ArtifactBaseline, ArtifactInventory, ArtifactPage, ArtifactRetirement:
		return maxStateRefs
	case KindControl:
		return maxControlRefs
	case KindState:
		return maxStateRefs
	case KindRequest:
		return MaxRequestRefs
	case KindCompaction:
		return maxCompactionRefs
	case KindKeys:
		return maxKeyRefs
	case KindPack:
		return maxPackRefs
	default:
		return 0
	}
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

// BoundedScopes checks the number of distinct scopes after bounding the raw listing.
func BoundedScopes(names []string) ([]string, error) {
	scopes := SortedScopes(names)
	if len(scopes) > MaxScopes {
		return nil, ErrDiscoveryLimit
	}
	return scopes, nil
}

const MaxScopes = 10000

var ErrDiscoveryLimit = errors.New("storage metadata listing exceeds the safety budget")
