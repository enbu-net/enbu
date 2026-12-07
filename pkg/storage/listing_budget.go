package storage

import (
	"slices"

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

type listingBudget struct {
	entries int
	bytes   int
}

func (b *listingBudget) add(name string) error {
	if b.entries >= maxRawListingEntries || len(name) > maxRawListingBytes-b.bytes {
		return ErrDiscoveryLimit
	}
	b.entries++
	b.bytes += len(name)
	return nil
}

func appendDiscoveryRef(revs []digest.Digest, kind Kind, rev digest.Digest) ([]digest.Digest, error) {
	if len(revs) >= MaxDiscoveryRefs(kind) {
		return nil, ErrDiscoveryLimit
	}
	return append(revs, rev), nil
}

type scopeListing struct {
	budget listingBudget
	seen   map[string]struct{}
	scopes []string
}

func newScopeListing() *scopeListing {
	return &scopeListing{seen: map[string]struct{}{}}
}

func (l *scopeListing) add(name string) error {
	if err := l.budget.add(name); err != nil {
		return err
	}
	scope, ok := scopeFromName(name)
	if !ok {
		return nil
	}
	if _, ok := l.seen[scope]; ok {
		return nil
	}
	if len(l.scopes) >= MaxScopes {
		return ErrDiscoveryLimit
	}
	l.seen[scope] = struct{}{}
	l.scopes = append(l.scopes, scope)
	return nil
}

func (l *scopeListing) result() []string {
	slices.Sort(l.scopes)
	return l.scopes
}
