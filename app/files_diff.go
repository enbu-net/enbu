package app

import (
	"context"
	"encoding/base64"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/dotenv"
)

// Change is what one side did to a variable since the version this device
// last wrote or took.
type Change string

// Changes a FileDiff reports.
const (
	ChangeNone    Change = ""
	ChangeAdded   Change = "added"
	ChangeRemoved Change = "removed"
	ChangeChanged Change = "changed"
	// ChangeDiffers is used when this device has no earlier version to
	// compare with: the two sides differ, and nobody knows who changed it.
	ChangeDiffers Change = "differs"
)

// VariableChange is how one variable differs between here and the
// environment. It names the variable only: values never leave the file.
type VariableChange struct {
	Name  string `json:"name"`
	Here  Change `json:"here"`
	There Change `json:"there"`
	// Conflict says both sides changed it differently: a push stops on it,
	// and a forced push keeps the value here.
	Conflict bool `json:"conflict"`
}

// FileDiff is how one file here differs from the environment's.
type FileDiff struct {
	Path  string        `json:"path"`
	State FileCondition `json:"state"`
	// KeyValue says both versions are files of KEY=VALUE lines, compared by
	// variable; any other file is compared by line.
	KeyValue  bool             `json:"key_value"`
	Variables []VariableChange `json:"variables"`
	// HereLines and ThereLines count the lines each side changed since the
	// earlier version, or that differ between them when there is none.
	HereLines  int `json:"here_lines"`
	ThereLines int `json:"there_lines"`
}

// DiffFiles compares the files at paths here (every file that is not up to
// date when paths is empty) with env's, without showing a value.
func (a *App) DiffFiles(ctx context.Context, env string, paths []string) (diffs []FileDiff, err error) {
	defer apperr.NormalizeInto(&err)
	explicit, err := cleanPaths(paths)
	if err != nil {
		return nil, err
	}
	s, resolved, err := a.openEnvironment(ctx, env)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	resource := s.resource(resolved.Name)
	read, err := s.readResource(ctx, resource, true)
	if err != nil && !IsNotFoundError(err) {
		return nil, err
	}
	files := map[string][]byte{}
	if read != nil {
		if err := conflictError(read.conflicts); err != nil {
			return nil, err
		}
		if files, err = read.content.files(); err != nil {
			return nil, err
		}
	}
	local, err := a.loadLocalState(s.workspace)
	if err != nil {
		return nil, err
	}
	record := localFiles(local, resource)
	root, err := os.OpenRoot(a.folder())
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	diffs = []FileDiff{}
	for _, p := range diffPaths(explicit, files, record) {
		state := fileState(root, p, files, record)
		if state == FileSynced && !explicit[p] {
			continue
		}
		here, base, hasBase, err := s.diffSides(ctx, root, read, resource, p, record)
		if err != nil {
			return nil, err
		}
		there, inEnv := files[p]
		d := diffFile(base, hasBase, here, there, inEnv)
		d.Path, d.State = p, state
		diffs = append(diffs, d)
	}
	return diffs, nil
}

// diffSides reads the copy of p here and the content this device last wrote
// or sent there, when it has one.
func (s *session) diffSides(ctx context.Context, root *os.Root, read *resourceRead, resource, p string, record map[string]config.FileRecord) (here, base []byte, hasBase bool, err error) {
	if regularFile(root, p) {
		if here, err = root.ReadFile(filepath.FromSlash(p)); err != nil {
			return nil, nil, false, err
		}
	}
	rec, known := record[p]
	if !known || read == nil {
		return here, nil, false, nil
	}
	b64, ok, err := s.fileBase(ctx, read.view, resource, p, rec)
	if err != nil || !ok {
		return here, nil, false, err
	}
	base, err = base64.StdEncoding.DecodeString(b64)
	return here, base, err == nil, nil
}

// diffPaths are the paths named, or every path of the environment and of
// the record, sorted.
func diffPaths(explicit map[string]bool, files map[string][]byte, record map[string]config.FileRecord) []string {
	if len(explicit) > 0 {
		return slices.Sorted(maps.Keys(explicit))
	}
	set := map[string]bool{}
	for p := range files {
		set[p] = true
	}
	for p := range record {
		set[p] = true
	}
	return slices.Sorted(maps.Keys(set))
}

// diffFile compares here and there, against base when hasBase.
func diffFile(base []byte, hasBase bool, here, there []byte, inEnv bool) FileDiff {
	hv, errH := dotenv.Parse(here)
	tv, errT := dotenv.Parse(there)
	bv, errB := dotenv.Parse(base)
	if errH == nil && errT == nil && (!hasBase || errB == nil) && inEnv {
		if !hasBase {
			bv = nil
		}
		return FileDiff{KeyValue: true, Variables: diffVariables(bv, hasBase, hv, tv)}
	}
	if !hasBase {
		n := changedLines(string(here), string(there))
		return FileDiff{Variables: []VariableChange{}, HereLines: n, ThereLines: n}
	}
	return FileDiff{Variables: []VariableChange{},
		HereLines:  changedLines(string(base), string(here)),
		ThereLines: changedLines(string(base), string(there))}
}

// diffVariables lists the variables here and there differ on, sorted, with
// what each side did since base.
func diffVariables(base map[string]string, hasBase bool, here, there map[string]string) []VariableChange {
	names := map[string]bool{}
	for _, m := range []map[string]string{base, here, there} {
		for k := range m {
			names[k] = true
		}
	}
	out := []VariableChange{}
	for _, name := range slices.Sorted(maps.Keys(names)) {
		hv, inH := here[name]
		tv, inT := there[name]
		if inH == inT && hv == tv {
			continue
		}
		if !hasBase {
			out = append(out, VariableChange{Name: name, Here: ChangeDiffers, There: ChangeDiffers})
			continue
		}
		c := VariableChange{Name: name, Here: change(base, here, name), There: change(base, there, name)}
		c.Conflict = c.Here != ChangeNone && c.There != ChangeNone
		out = append(out, c)
	}
	return out
}

// change is what side did to name since base.
func change(base, side map[string]string, name string) Change {
	bv, inB := base[name]
	sv, inS := side[name]
	switch {
	case inB == inS && bv == sv:
		return ChangeNone
	case !inB:
		return ChangeAdded
	case !inS:
		return ChangeRemoved
	}
	return ChangeChanged
}

// maxDiffLines bounds the line comparison, which takes time in the product
// of the two line counts.
const maxDiffLines = 4096

// changedLines counts the lines of a and b outside their longest common
// subsequence: the lines one removed or added to get the other.
func changedLines(a, b string) int {
	if a == b {
		return 0
	}
	al, bl := strings.Split(a, "\n"), strings.Split(b, "\n")
	if len(al) > maxDiffLines || len(bl) > maxDiffLines {
		return max(len(al), len(bl))
	}
	prev, cur := make([]int, len(bl)+1), make([]int, len(bl)+1)
	for i := range al {
		for j := range bl {
			if al[i] == bl[j] {
				cur[j+1] = prev[j] + 1
			} else {
				cur[j+1] = max(prev[j+1], cur[j])
			}
		}
		prev, cur = cur, prev
	}
	common := prev[len(bl)]
	return len(al) + len(bl) - 2*common
}
