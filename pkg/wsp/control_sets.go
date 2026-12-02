package wsp

import (
	"slices"
	"strings"

	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/opencontainers/go-digest"
)

// TakeoverSet lists the heads of one resource a Control vouches for.
type TakeoverSet struct {
	Resource string          `cbor:"resource"`
	Heads    []digest.Digest `cbor:"heads"` // sorted, unique, not empty
}

// maxTakeoverSet bounds the heads one resource lists.
const maxTakeoverSet = 4096

// TakeoverHeads returns the heads c vouches for in resource.
func (c Control) TakeoverHeads(resource string) []digest.Digest {
	for _, set := range c.Takeovers {
		if set.Resource == resource {
			return set.Heads
		}
	}
	return nil
}

// CompactionSet lists the records in force for one resource.
type CompactionSet struct {
	Resource string          `cbor:"resource"`
	Records  []digest.Digest `cbor:"records"` // sorted, unique, not empty
}

// maxCompactionSet bounds the records one resource lists, beyond the
// MaxCompactions a compaction leaves, so a fork resolution joining several
// compactions still fits.
const maxCompactionSet = 4096

// CompactionRecords returns the records c lists for resource.
func (c Control) CompactionRecords(resource string) []digest.Digest {
	for _, set := range c.Compactions {
		if set.Resource == resource {
			return set.Records
		}
	}
	return nil
}

// SetCompactionRecords makes records the records of resource; none removes it.
func (c *Control) SetCompactionRecords(resource string, records []digest.Digest) {
	records = append([]digest.Digest(nil), records...)
	sortDigests(records)
	records = slices.Compact(records)
	sets := slices.DeleteFunc(cloneCompactions(c.Compactions), func(set CompactionSet) bool { return set.Resource == resource })
	if len(records) > 0 {
		sets = append(sets, CompactionSet{Resource: resource, Records: records})
	}
	slices.SortFunc(sets, func(a, b CompactionSet) int { return strings.Compare(a.Resource, b.Resource) })
	if len(sets) == 0 {
		sets = nil
	}
	c.Compactions = sets
}

func cloneCompactions(sets []CompactionSet) []CompactionSet {
	if sets == nil {
		return nil
	}
	out := make([]CompactionSet, len(sets))
	for i, set := range sets {
		out[i] = CompactionSet{Resource: set.Resource, Records: slices.Clone(set.Records)}
	}
	return out
}

// resourceSet is a list of digests kept per resource: the compaction records
// or the takeover heads of a Control.
type resourceSet interface {
	resource() string
	digests() []digest.Digest
}

func (s CompactionSet) resource() string         { return s.Resource }
func (s CompactionSet) digests() []digest.Digest { return s.Records }
func (s TakeoverSet) resource() string           { return s.Resource }
func (s TakeoverSet) digests() []digest.Digest   { return s.Heads }

// setKind names a kind of resourceSet in errors and bounds its size.
type setKind struct {
	name, item string
	limit      int
}

var (
	compactionSets = setKind{name: "compaction", item: "record", limit: maxCompactionSet}
	takeoverSets   = setKind{name: "takeover", item: "head", limit: maxTakeoverSet}
)

// validResourceSets checks that sets name sorted, unique resources, each
// with 1..limit sorted, unique digests.
func validResourceSets[S resourceSet](sets []S, kind setKind) error {
	for i, set := range sets {
		resource := set.resource()
		if resource == "" {
			return invalid("%ss name no resource", kind.name)
		}
		if i > 0 && sets[i-1].resource() >= resource {
			return invalid("%ss must be sorted by unique resource", kind.name)
		}
		if n := len(set.digests()); n == 0 || n > kind.limit {
			return invalid("%ss of %s must list 1..%d %ss", kind.name, resource, kind.limit, kind.item)
		}
		if err := validDigests(set.digests(), kind.name+" "+kind.item); err != nil {
			return err
		}
	}
	return nil
}

// validDigests checks that ds are sorted, unique SHA-256 digests; what names
// one of them in errors.
func validDigests(ds []digest.Digest, what string) error {
	for i, d := range ds {
		if err := validDigest(d); err != nil {
			return invalid("%s: %v", what, err)
		}
		if i > 0 && ds[i-1] >= d {
			return invalid("%ss must be sorted and unique", what)
		}
	}
	return nil
}

func validDigest(d digest.Digest) error {
	if storage.IsSHA256(d) {
		return nil
	}
	if err := d.Validate(); err != nil {
		return err
	}
	if d.Algorithm() != digest.SHA256 {
		return invalid("unsupported digest algorithm")
	}
	return nil
}
