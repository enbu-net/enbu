package environment

import (
	"encoding/base64"
	"maps"
	"slices"
	"strings"

	"github.com/enbu-net/enbu/pkg/dotenv"
	"github.com/enbu-net/enbu/pkg/merge"
)

// Concurrent changes merge variable by variable in every key-value file,
// whatever its name: before heads are merged, the variables of each file
// whose content parses as dotenv are laid out beside it as keys of their own
// (explode), and after the merge the file is written again from the merged
// variables (implode). So two people changing different variables never
// conflict, and two changing one variable differently see that variable as
// the conflict, by its file and name. The file keeps the comments and order
// the line by line merge of its text gives.

// layoutKey holds, while heads merge, the text of the environment's own .env
// file under a name no file can have, so a rename (which moves the file to
// the new name's path) merges with an edit of the file like any other change.
// Its variables are plain keys.
var layoutKey = FileKey("")

// varPrefix starts the key of a variable of a key-value file other than the
// environment's own .env while heads merge: varPrefix + path + ":" + name. A
// path enbu writes has no ':', and a variable name never does.
const varPrefix = metaPrefix + "var:"

// layoutMark starts, inside a file key, the layout of another key-value file
// while heads merge: fileKey(":" + path), a path no file can have. It stays a
// file key so its text merges line by line.
const layoutMark = ":"

// kvFile names where one key-value file's text and variables sit while heads
// merge.
type kvFile struct {
	path   string // the file's path in the environment
	layout string // the key of its text
	prefix string // what starts the key of each of its variables
}

func outputFile(output string) kvFile {
	return kvFile{path: output, layout: layoutKey}
}

func otherFile(path string) kvFile {
	return kvFile{path: path, layout: FileKey(layoutMark + path), prefix: varPrefix + path + ":"}
}

func (f kvFile) varKey(name string) string { return f.prefix + name }

// variable is the name of f's variable at key, if key is one.
func (f kvFile) variable(key string) (string, bool) {
	if f.prefix == "" {
		return key, !IsMetaKey(key)
	}
	name, ok := strings.CutPrefix(key, f.prefix)
	return name, ok && name != "" && !strings.Contains(name, ":")
}

// splitVarKey is the file and variable a key of another key-value file's
// variable names.
func splitVarKey(key string) (path, name string, ok bool) {
	rest, ok := strings.CutPrefix(key, varPrefix)
	i := strings.LastIndex(rest, ":")
	if !ok || i <= 0 || i == len(rest)-1 {
		return "", "", false
	}
	return rest[:i], rest[i+1:], true
}

// parseLayout reads stored file content as a key-value file.
func parseLayout(encoded string) (*dotenv.Document, error) {
	data, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, err
	}
	return dotenv.ParseDocument(data)
}

// Explode lays the variables of every key-value file of m out as keys, and
// moves each such file to its layout key. A file that does not parse stays a
// file.
func Explode(m map[string]string) map[string]string {
	output := Content(m).Output()
	out := maps.Clone(m)
	for _, key := range slices.Sorted(maps.Keys(m)) {
		path, ok := strings.CutPrefix(key, FilePrefix)
		if !ok || key == layoutKey || strings.HasPrefix(path, layoutMark) {
			continue
		}
		doc, err := parseLayout(m[key])
		if err != nil {
			continue
		}
		f := otherFile(path)
		if path == output {
			f = outputFile(output)
		}
		delete(out, key)
		out[f.layout] = m[key]
		for name, value := range doc.Values() {
			out[f.varKey(name)] = value
		}
	}
	return out
}

// LayoutFor is the layout key a choice on the file key FileKey(path) applies
// to in heads, or "" when no head laid that file out.
func LayoutFor(key string, heads []map[string]string) string {
	path, ok := strings.CutPrefix(key, FilePrefix)
	if !ok {
		return ""
	}
	for _, h := range heads {
		if path == Content(h).Output() {
			if _, ok := h[layoutKey]; ok {
				return layoutKey
			}
		}
		if f := otherFile(path); hasKey(h, f.layout) {
			return f.layout
		}
	}
	return ""
}

func hasKey(m map[string]string, key string) bool {
	_, ok := m[key]
	return ok
}

// ExplodeChoices is choices with a choice made on a key-value file also made
// on its layout key, where its heads merge it.
func ExplodeChoices(choices map[string]merge.Choice, heads []map[string]string) map[string]merge.Choice {
	out := maps.Clone(choices)
	for key, c := range choices {
		if layout := LayoutFor(key, heads); layout != "" {
			out[layout] = c
		}
	}
	return out
}

// Implode writes the merged variables of every key-value file back into it.
// heads are the exploded contents that were merged. A conflict on a file
// itself is dropped when the heads' files differ only in their variables,
// which the variable conflicts (or merged values) settle; when they also
// differ in comments or blank lines, a person decides on the file, which the
// conflict names by its path.
func Implode(merged map[string]string, conflicts []merge.Conflict, heads []map[string]string) (map[string]string, []merge.Conflict) {
	files := []kvFile{outputFile(Content(merged).Output())}
	seen := map[string]bool{}
	note := func(path string) {
		if !seen[path] {
			seen[path] = true
			files = append(files, otherFile(path))
		}
	}
	for key := range merged {
		if path, _, ok := splitVarKey(key); ok {
			note(path)
		} else if path, ok := strings.CutPrefix(key, FilePrefix+layoutMark); ok {
			note(path)
		}
	}
	for _, c := range conflicts {
		if path, ok := strings.CutPrefix(c.Key, FilePrefix+layoutMark); ok {
			note(path)
		}
	}
	slices.SortFunc(files[1:], func(a, b kvFile) int { return strings.Compare(a.path, b.path) })
	for _, f := range files {
		conflicts = implodeFile(merged, conflicts, heads, f)
	}
	return merged, conflicts
}

// implodeFile writes f's merged variables back into f.
func implodeFile(merged map[string]string, conflicts []merge.Conflict, heads []map[string]string, f kvFile) []merge.Conflict {
	key := FileKey(f.path)
	vars := map[string]string{}
	for k, v := range merged {
		if name, ok := f.variable(k); ok {
			vars[name] = v
			delete(merged, k)
		}
	}
	text, hadLayout := merged[f.layout]
	delete(merged, f.layout)
	var layout *dotenv.Document
	kept := conflicts[:0]
	for _, c := range conflicts {
		if c.Key != f.layout {
			kept = append(kept, c)
			continue
		}
		if l, ok := commonLayout(heads, f.layout); ok {
			layout = l
			continue
		}
		c.Key = key
		kept = append(kept, c)
	}
	conflicts = kept
	if layout == nil && hadLayout {
		if layout = fileLayout(text, f.layout, heads); layout == nil {
			// Not a key-value file: no variables came from it.
			merged[key] = text
			return conflicts
		}
	}
	if layout == nil {
		if len(vars) == 0 {
			return conflicts
		}
		layout = &dotenv.Document{}
	}
	for _, k := range layout.Keys() {
		if _, ok := vars[k]; !ok {
			layout.Unset(k)
		}
	}
	for _, k := range slices.Sorted(maps.Keys(vars)) {
		if err := layout.Set(k, vars[k]); err != nil {
			// A value Format refuses stays a key, as stored.
			merged[f.varKey(k)] = vars[k]
		}
	}
	// A file the merge kept stays, even empty; one only variables came to
	// (its file removed) exists while it has some.
	if data := layout.Bytes(); hadLayout || len(data) > 0 {
		merged[key] = base64.StdEncoding.EncodeToString(data)
	} else {
		delete(merged, key)
	}
	return conflicts
}

// fileLayout is the layout of text, a merged key-value file, or nil when it
// does not parse.
func fileLayout(text, layoutKey string, heads []map[string]string) *dotenv.Document {
	doc, err := parseLayout(text)
	if err != nil {
		// Heads that added one variable in different places merge, line by
		// line, into a file naming it twice: lay the variables out as a head
		// that reads did instead.
		return readableLayout(heads, layoutKey)
	}
	return doc
}

// readableLayout is the file at layoutKey of the first head that has one
// enbu can read, or nil.
func readableLayout(heads []map[string]string, layoutKey string) *dotenv.Document {
	for _, h := range heads {
		v, ok := h[layoutKey]
		if !ok {
			continue
		}
		if doc, err := parseLayout(v); err == nil {
			return doc
		}
	}
	return nil
}

// commonLayout is the file at layoutKey of the first head that has one, if
// every head that has one agrees with it on everything but the variables.
func commonLayout(heads []map[string]string, layoutKey string) (*dotenv.Document, bool) {
	var first *dotenv.Document
	for _, h := range heads {
		v, ok := h[layoutKey]
		if !ok {
			continue
		}
		doc, err := parseLayout(v)
		if err != nil {
			return nil, false
		}
		if first == nil {
			first = doc
			continue
		}
		if !slices.Equal(doc.Other(), first.Other()) {
			return nil, false
		}
	}
	return first, first != nil
}

// IsLayout reports whether key holds the layout of a key-value file in an
// exploded content (its comments, order and quoting), not a value.
func IsLayout(key string) bool {
	path, ok := strings.CutPrefix(key, FilePrefix)
	return ok && (key == layoutKey || strings.HasPrefix(path, layoutMark))
}
