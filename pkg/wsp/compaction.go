package wsp

import (
	"context"
	"errors"
	"slices"

	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/opencontainers/go-digest"
)

// Compaction is a record that revisions of one resource were removed from
// storage. Removing revisions would otherwise look like a rollback to every
// device that accepted one of them, and leave the parents of the oldest kept
// revisions missing.
//
// A record carries no signature: its authority is the Control. An admin
// publishes the record, then a Control that lists its digest under the
// resource (Control.Compactions), and deletes only after that. A device
// counts only the records the current Control head lists, fetched by name, so
// an admin who was removed or demoted cannot excuse anything: a Control it
// signs after that is on a branch the merge discards (MergeCompactions).
//
// Everything removed is outside Floor: Floor and the revisions descending from
// it were kept. A device excuses an accepted revision that storage no longer
// shows only when a listed record lists it and the record's floor is still
// shown (or was itself removed by a later record whose floor is shown), so the
// view always holds a descendant of what it excuses.
type Compaction struct {
	Workspace string          `cbor:"workspace"`
	Resource  string          `cbor:"resource"`
	Floor     digest.Digest   `cbor:"floor"`
	Removed   []digest.Digest `cbor:"removed"` // sorted, unique
}

// MaxCompactionRemoved bounds the revisions one record lists. A compaction
// that removes more publishes several records with the same floor.
const MaxCompactionRemoved = 4000

// MaxCompactions bounds how many records of one resource a compaction leaves
// in the Control. A compaction replaces the records it read (Consolidate), so
// they stay about one per MaxCompactionRemoved revisions ever removed, and it
// refuses to leave more than this (an App may set a lower bound).
const MaxCompactions = 1000

// VerifiedCompaction is a record the Control head lists.
type VerifiedCompaction struct {
	Compaction
	Digest digest.Digest
}

func (c Compaction) validate() error {
	if c.Workspace == "" || c.Resource == "" {
		return invalid("compaction has no workspace or resource")
	}
	if err := validDigest(c.Floor); err != nil {
		return invalid("compaction floor: %v", err)
	}
	if len(c.Removed) == 0 || len(c.Removed) > MaxCompactionRemoved {
		return invalid("compaction must remove 1..%d revisions", MaxCompactionRemoved)
	}
	for i, d := range c.Removed {
		if err := validDigest(d); err != nil {
			return invalid("compaction removed: %v", err)
		}
		if i > 0 && c.Removed[i-1] >= d {
			return invalid("compaction removed must be sorted and unique")
		}
		if d == c.Floor {
			return invalid("compaction removes its floor")
		}
	}
	return nil
}

// Scope is the storage listing bucket of the record, the scope of its resource.
func (c Compaction) Scope() string { return storage.StateScope(c.Workspace, c.Resource) }

// EncodeCompaction returns the stored bytes of c. Its digest is what a Control lists.
func EncodeCompaction(c Compaction) ([]byte, error) {
	c.Removed = append([]digest.Digest(nil), c.Removed...)
	sortDigests(c.Removed)
	if err := c.validate(); err != nil {
		return nil, err
	}
	return encMode.Marshal(c)
}

// DecodeCompaction checks a stored record of workspace and resource that was
// fetched as rev.
func DecodeCompaction(workspace, resource string, rev digest.Digest, blob []byte) (*VerifiedCompaction, error) {
	if digest.SHA384.FromBytes(blob) != rev {
		return nil, invalid("compaction does not match its revision %s", rev)
	}
	var c Compaction
	if err := decodeCanonical(blob, &c); err != nil {
		return nil, err
	}
	if err := c.validate(); err != nil {
		return nil, err
	}
	if c.Workspace != workspace || c.Resource != resource {
		return nil, invalid("compaction is for %s/%s, not %s/%s", c.Workspace, c.Resource, workspace, resource)
	}
	return &VerifiedCompaction{Compaction: c, Digest: rev}, nil
}

// LoadCompactions fetches, by name, the records of a resource that head lists.
// A record storage does not serve, or serves damaged, excuses nothing: it may
// have been replaced and deleted after a newer Control than head.
func LoadCompactions(ctx context.Context, store storage.Store, head *Verified, workspace, resource string) ([]*VerifiedCompaction, error) {
	scope := storage.StateScope(workspace, resource)
	var out []*VerifiedCompaction
	for _, rev := range head.CompactionRecords(resource) {
		blob, err := fetchHead(ctx, store, storage.KindCompaction, scope, rev)
		switch {
		case errors.Is(err, storage.ErrNotFound), errors.Is(err, storage.ErrCorrupt):
			continue
		case err != nil:
			return nil, err
		}
		c, err := DecodeCompaction(workspace, resource, rev, blob)
		if err != nil {
			continue
		}
		out = append(out, c)
	}
	return out, nil
}

// Compacted is what the records of a resource say about the view storage shows.
type Compacted struct {
	// Removed holds the revisions a record excuses: listed by a record whose
	// floor the view holds, or whose floor is itself excused.
	Removed map[digest.Digest]bool
	// Floors are the floors the view holds. A head that does not descend from
	// every one of them was built on removed history.
	Floors []digest.Digest
	// FloorOf names the floor of each record, by the record's digest.
	FloorOf map[digest.Digest]digest.Digest
	// listed are the revisions the counted records remove, deleted or not.
	listed map[digest.Digest]bool
}

// Compute applies records to graph g.
func Compute(records []*VerifiedCompaction, g *Graph) Compacted {
	out := Compacted{Removed: map[digest.Digest]bool{}, FloorOf: map[digest.Digest]digest.Digest{}}
	floorShown := map[digest.Digest]bool{}
	for _, r := range records {
		out.FloorOf[r.Digest] = r.Floor
		if g.Has(r.Floor) && !floorShown[r.Floor] {
			floorShown[r.Floor] = true
			out.Floors = append(out.Floors, r.Floor)
		}
	}
	sortDigests(out.Floors)
	applied := countedRecords(records, g)
	for i, r := range records {
		if applied[i] {
			for _, d := range r.Removed {
				if !g.Has(d) {
					out.Removed[d] = true
				}
			}
		}
	}
	// A later compaction removes the floor of an earlier one. While it is
	// deleting, a listing can still show that old floor, but no longer the
	// revisions joining it to the new floor. Neither head would then descend
	// from both floors, so a floor an applied record removes does not count.
	out.listed = map[digest.Digest]bool{}
	for i, r := range records {
		if applied[i] {
			for _, d := range r.Removed {
				out.listed[d] = true
			}
		}
	}
	current := slices.DeleteFunc(slices.Clone(out.Floors), func(f digest.Digest) bool { return out.listed[f] })
	if len(current) > 0 {
		out.Floors = current
	}
	return out
}

// countedRecords reports which records count: a record counts once its floor
// is shown or excused. Excusing one floor can make an older record count, so
// it repeats until nothing changes.
func countedRecords(records []*VerifiedCompaction, g *Graph) []bool {
	excused := map[digest.Digest]bool{}
	applied := make([]bool, len(records))
	for progress := true; progress; {
		progress = false
		for i, r := range records {
			if applied[i] || (!g.Has(r.Floor) && !excused[r.Floor]) {
				continue
			}
			applied[i] = true
			progress = true
			for _, d := range r.Removed {
				if !g.Has(d) {
					excused[d] = true
				}
			}
		}
	}
	return applied
}

// Consolidate is what a compaction of g publishes in place of the records the
// Control lists, so records do not pile up with every compaction. list is everything it
// lists: what it removes now and every revision a counted record lists that it
// does not keep. Its records then excuse all the records it replaces did, for
// a device offline across any number of compactions. replaced are the records
// its Control drops, deleted once that Control is published: every counted
// record that lists nothing it keeps and whose floor it does not keep. A
// record that does not count, one that lists a revision this compaction
// keeps (written by a concurrent compaction with a higher floor, whose
// deletions may still be running), or one whose floor it keeps stays: a
// floor may count only through the record that was added while it counted
// (protocol.Authority.KeptByCompaction), and a new record added now need
// not show that.
func Consolidate(records []*VerifiedCompaction, g *Graph, kept map[digest.Digest]bool, removed []digest.Digest) (list, replaced []digest.Digest) {
	listed := map[digest.Digest]bool{}
	for _, d := range removed {
		listed[d] = true
	}
	for i, applied := range countedRecords(records, g) {
		if !applied {
			continue
		}
		r := records[i] //nolint:gosec // countedRecords returns one entry per record.
		keepsOne := false
		for _, d := range r.Removed {
			if kept[d] {
				keepsOne = true
			} else {
				listed[d] = true
			}
		}
		if !keepsOne && !kept[r.Floor] {
			replaced = append(replaced, r.Digest)
		}
	}
	for d := range listed {
		list = append(list, d)
	}
	sortDigests(list)
	sortDigests(replaced)
	return list, replaced
}

// RecordsFor is how many records list n revisions.
func RecordsFor(n int) int { return (n + MaxCompactionRemoved - 1) / MaxCompactionRemoved }

// Excuses reports whether d may be absent from the view.
func (c Compacted) Excuses(d digest.Digest) bool { return c.Removed[d] }

// AboveFloors reports whether revision d of g descends from every floor the view holds.
func (c Compacted) AboveFloors(g *Graph, d digest.Digest) bool {
	if len(c.Floors) == 0 {
		return true
	}
	anc := g.Ancestors(d)
	for _, f := range c.Floors {
		if !anc[f] {
			return false
		}
	}
	return true
}

// Mergeable reports whether revision d may be merged: it is no revision a
// record removes. A head below a floor that no record lists was published
// while a compaction ran, which listed storage before it showed the head. Its
// history may be gone, but it is an acknowledged write, so it is merged rather
// than set aside, against every head as a possible base when its merge base
// is gone.
func (c Compacted) Mergeable(d digest.Digest) bool { return !c.listed[d] }
