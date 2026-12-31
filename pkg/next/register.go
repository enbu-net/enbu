package next

import (
	"crypto/sha256"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	wire "github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// IDs are inside encrypted changes and snapshots. Independent creations of
// the same logical name must conflict even if both writers started offline.
func fileID(s Scope, name string) wire.ArtifactID {
	d := sha256.Sum256(append(associated(s, "file"), name...))
	return wire.ArtifactID(d[:16])
}

func validName(s string) bool {
	if len(s) == 0 || len(s) > 512 || !utf8.ValidString(s) || s == "." || s == ".." || strings.TrimSpace(s) != s {
		return false
	}
	return !strings.ContainsAny(s, "/\\") && !strings.ContainsFunc(s, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) })
}

type change struct {
	id      wire.StatementID
	author  DeviceID
	edits   []wire.Edit
	key     string
	missing int
}

func (x *change) wipe() {
	for i := range x.edits {
		wipe(x.edits[i].Value)
	}
}

func (v *view) sorted() []wire.SnapshotCandidate {
	rows := make([]wire.SnapshotCandidate, 0, len(v.live))
	for _, x := range v.live {
		rows = append(rows, *x)
	}
	slices.SortFunc(rows, func(a, b wire.SnapshotCandidate) int { return order(a.Version, b.Version) })
	return rows
}

func (v *view) heads(name string) []wire.VersionID {
	id := fileID(v.scope, name)
	out := []wire.VersionID{}
	for k := range v.live {
		if k.Artifact == id {
			out = append(out, k)
		}
	}
	slices.SortFunc(out, order)
	return out
}

// replay is the only register transition, used by both Sync and Cut.
// Dependencies reference known versions, including those already replaced.
// Every output of a batch is visible before releasing a dependent batch.
func (v *view) replay(xs []*change) {
	v.track(xs)
	defer v.remember()
	ready, waiting := v.dependencies(xs)
	for len(ready) > 0 {
		x := ready[0]
		ready = ready[1:]
		if !v.canApply(x) {
			v.quarantine(x.key)
			x.wipe()
			continue
		}
		v.apply(x)
		for i := range x.edits {
			version := wire.VersionID{Commit: x.id, Artifact: x.edits[i].Artifact}
			for _, w := range waiting[version] {
				w.missing--
				if w.missing == 0 {
					ready = append(ready, w)
				}
			}
			delete(waiting, version)
		}
	}
	for _, x := range xs {
		if x.missing != 0 {
			v.withhold(x, false)
		}
	}
}

func (v *view) canApply(x *change) bool {
	if !v.canWrite(x.author) || len(x.edits) == 0 {
		return false
	}
	for i := range x.edits {
		e := &x.edits[i]
		if v.known[wire.VersionID{Artifact: e.Artifact, Commit: x.id}] {
			return false
		}
		if e.Value == nil {
			if len(e.Observed) == 0 || v.names[e.Artifact] == "" {
				return false
			}
		} else {
			name := e.Value.Metadata.Name
			if !validFile(name) || e.Artifact != fileID(v.scope, name) {
				return false
			}
			if prior := v.names[e.Artifact]; prior != "" && name != prior {
				return false
			}
		}
	}
	return true
}

func (v *view) apply(x *change) {
	for i := range x.edits {
		e := &x.edits[i]
		v.deriveLineage(e)
		for _, old := range e.Observed {
			if row := v.live[old]; row != nil {
				v.retired = append(v.retired, chunks(v.scope, row.Value)...)
				if v.wanted[old] {
					v.past[old] = row
				} else {
					wipe(row.Value)
				}
				delete(v.live, old)
			}
		}
		k := wire.VersionID{Commit: x.id, Artifact: e.Artifact}
		if e.Value != nil {
			v.names[e.Artifact] = e.Value.Metadata.Name
		}
		if len(e.Observed) == 1 && v.wanted[e.Observed[0]] && (e.Value != nil || e.Base != nil && *e.Base == e.Observed[0]) {
			v.parents[k] = e.Observed[0]
		}
		v.live[k] = &wire.SnapshotCandidate{Version: k, Value: e.Value, Author: x.author}
		v.known[k] = true
	}
	v.applied = append(v.applied, x.id)
	v.retired = append(v.retired, x.key)
}

// File carries the exact observation token required for replacement.
// Only explicit resolution may replace more than one head.
type File struct {
	Name       string
	Versions   []Version
	Token      string
	Restorable bool
	Related    bool
}
type Version struct {
	ID      ID
	Author  DeviceID
	Deleted bool
	Size    uint64
}

func token(heads []wire.VersionID) string {
	if len(heads) == 0 {
		return ""
	}
	h := sha256.New()
	for _, k := range heads {
		_, _ = h.Write(k.Artifact[:])
		_, _ = h.Write(k.Commit[:])
	}
	return hexID(ID(h.Sum(nil)))
}

func (v *view) files() ([]File, Protection) {
	var tally protectionTally
	files := []File{}
	heads := make([]wire.VersionID, 0, len(v.live))
	for _, r := range v.sorted() {
		name := v.names[r.Version.Artifact]
		if len(files) == 0 || files[len(files)-1].Name != name {
			if len(files) > 0 {
				files[len(files)-1].Token = token(heads)
			}
			heads = heads[:0]
			files = append(files, File{Name: name})
		}
		heads = append(heads, r.Version)
		last := &files[len(files)-1]
		version := Version{ID: ID(r.Version.Commit), Author: r.Author, Deleted: r.Value == nil}
		if r.Value != nil {
			version.Size = uint64(len(r.Value.Material.Inline))
			if b, _ := descriptor(r.Value); b != nil {
				clear(b.Key)
				version.Size = b.Size
				tally.add(b, &v.snap.Rotation)
			}
		}
		last.Versions = append(last.Versions, version)
	}
	if len(files) > 0 {
		files[len(files)-1].Token = token(heads)
	}
	slices.SortFunc(files, func(a, b File) int { return strings.Compare(a.Name, b.Name) })
	for i := range files {
		f := &files[i]
		p := v.snap.History[fileID(v.scope, f.Name)]
		if p != nil && p.Token == f.Token {
			f.Restorable = !slices.ContainsFunc(f.Versions, func(v Version) bool { return !v.Deleted })
			if f.Restorable {
				// Keep the full observation token even though only one undo
				// action is shown for duplicate deletions.
				f.Versions = f.Versions[:1]
			}
			f.Related = len(f.Versions) == 2 && !f.Versions[0].Deleted && !f.Versions[1].Deleted
		}
	}
	return files, tally.result(v)
}

func (v *view) dependencies(xs []*change) ([]*change, map[wire.VersionID][]*change) {
	waiting := map[wire.VersionID][]*change{}
	ready := make([]*change, 0, len(xs))
	seen := map[wire.StatementID]bool{}
	for _, x := range xs {
		if seen[x.id] {
			v.invalid++
			x.wipe()
			continue
		}
		seen[x.id] = true
		for i := range x.edits {
			for _, prior := range x.edits[i].Observed {
				if !v.known[prior] {
					waiting[prior] = append(waiting[prior], x)
					x.missing++
				}
			}
		}
		if x.missing == 0 {
			ready = append(ready, x)
		}
	}
	return ready, waiting
}
