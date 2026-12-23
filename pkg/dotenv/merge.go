package dotenv

import (
	"maps"
	"slices"
	"strings"
)

// Merge merges two changes of a .env file against their base variable by
// variable: a variable only one side changed, added or removed takes that
// side, and one both changed the same way takes it. It is for what a line by
// line merge cannot settle, such as two people each adding a variable at the
// end. It reports false when a variable was changed differently on both
// sides, when both sides changed the text that is not an assignment
// (comments, blank lines), or when any of the three is not a .env file: it
// never picks one person's change over another's.
func Merge(base, ours, theirs []byte) ([]byte, bool) {
	return merge(base, ours, theirs, false)
}

// MergeKeepingOurs merges like Merge, but where both sides changed a
// variable, or the text around the variables, differently it keeps ours, so
// a forced push overrides only what the two sides disagree on and keeps the
// variables someone else added or changed alone. It fails only when a side
// is not a key-value file.
func MergeKeepingOurs(base, ours, theirs []byte) ([]byte, bool) {
	return merge(base, ours, theirs, true)
}

func merge(base, ours, theirs []byte, keepOurs bool) ([]byte, bool) {
	b, errB := ParseDocument(base)
	o, errO := ParseDocument(ours)
	t, errT := ParseDocument(theirs)
	if errB != nil || errO != nil || errT != nil {
		return nil, false
	}
	layout, ok := mergeLayout(b, o, t)
	if !ok && keepOurs {
		layout, ok = o, true
	}
	if !ok {
		return nil, false
	}
	m := documentMerge{ours: o.indexedEntries(), theirs: t.indexedEntries()}
	if m.merged, ok = mergeValues(b.indexedEntries(), m.ours, m.theirs, keepOurs); !ok {
		return nil, false
	}
	data := m.render(layout).Bytes()
	if check, err := Parse(data); err != nil || !maps.Equal(check, m.merged) {
		return nil, false
	}
	return data, true
}

// mergeLayout picks the side that changed the text around the variables, or
// the base; if both sides changed it, a person decides.
func mergeLayout(b, o, t *Document) (*Document, bool) {
	oSame, tSame := slices.Equal(o.Other(), b.Other()), slices.Equal(t.Other(), b.Other())
	switch {
	case oSame && tSame:
		return b, true
	case oSame:
		return t, true
	case tSame:
		return o, true
	}
	return nil, false
}

// mergeValues merges the variables: a side that left one as the base had it
// takes the other side's. A variable both changed differently fails the
// merge, or takes ours with keepOurs.
func mergeValues(bv, ov, tv map[string]entry, keepOurs bool) (map[string]string, bool) {
	keys := map[string]bool{}
	for _, m := range []map[string]entry{bv, ov, tv} {
		for k := range m {
			keys[k] = true
		}
	}
	merged := make(map[string]string, len(keys))
	for k := range keys {
		bval, inB := bv[k]
		oval, inO := ov[k]
		tval, inT := tv[k]
		switch {
		case inO == inB && oval.Value == bval.Value:
			if inT {
				merged[k] = tval.Value
			}
		case inT == inB && tval.Value == bval.Value, inO == inT && oval.Value == tval.Value:
			if inO {
				merged[k] = oval.Value
			}
		case keepOurs:
			if inO {
				merged[k] = oval.Value
			}
		default:
			return nil, false
		}
	}
	return merged, true
}

// documentMerge lays merged variables out as text.
type documentMerge struct {
	ours, theirs map[string]entry
	merged       map[string]string
}

// text is the line of a changed or added variable: the text of the side that
// wrote it. Whichever side is "ours", the result is the same.
func (m *documentMerge) text(k string) string {
	a, c := "", ""
	if e, ok := m.ours[k]; ok && e.Value == m.merged[k] {
		a = e.Text
	}
	if e, ok := m.theirs[k]; ok && e.Value == m.merged[k] {
		c = e.Text
	}
	switch {
	case a == "":
		return c
	case c == "" || a < c:
		return a
	}
	return c
}

// render follows layout and puts the variables it lacks at the end, by name.
func (m *documentMerge) render(layout *Document) *Document {
	out := &Document{entries: make([]entry, 0, len(layout.entries))}
	in := map[string]bool{}
	for _, e := range layout.entries {
		if e.Key == "" {
			out.entries = append(out.entries, e)
			continue
		}
		v, ok := m.merged[e.Key]
		if !ok {
			continue
		}
		in[e.Key] = true
		if v != e.Value {
			e = entry{Key: e.Key, Value: v, Text: m.text(e.Key)}
		}
		out.entries = append(out.entries, e)
	}
	for _, k := range slices.Sorted(maps.Keys(m.merged)) {
		if in[k] {
			continue
		}
		if n := len(out.entries); n > 0 && !strings.HasSuffix(out.entries[n-1].Text, "\n") {
			out.entries[n-1].Text += "\n"
		}
		out.entries = append(out.entries, entry{Key: k, Value: m.merged[k], Text: m.text(k)})
	}
	return out
}
