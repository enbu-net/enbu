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
	b, errB := ParseDocument(base)
	o, errO := ParseDocument(ours)
	t, errT := ParseDocument(theirs)
	if errB != nil || errO != nil || errT != nil {
		return nil, false
	}
	// The layout comes from the side that changed the text around the
	// variables, or the base; if both sides changed it, a person decides.
	layout := b
	switch {
	case slices.Equal(o.Other(), b.Other()) && slices.Equal(t.Other(), b.Other()):
	case slices.Equal(o.Other(), b.Other()):
		layout = t
	case slices.Equal(t.Other(), b.Other()):
		layout = o
	default:
		return nil, false
	}
	bv, ov, tv := b.Values(), o.Values(), t.Values()
	keys := map[string]bool{}
	for _, m := range []map[string]string{bv, ov, tv} {
		for k := range m {
			keys[k] = true
		}
	}
	merged := map[string]string{}
	for _, k := range slices.Sorted(maps.Keys(keys)) {
		bval, inB := bv[k]
		oval, inO := ov[k]
		tval, inT := tv[k]
		switch {
		case inO == inB && oval == bval:
			if inT {
				merged[k] = tval
			}
		case inT == inB && tval == bval, inO == inT && oval == tval:
			if inO {
				merged[k] = oval
			}
		default:
			return nil, false
		}
	}
	// A changed or added variable keeps the text of the side that wrote it.
	// Whichever side is "ours", the result is the same.
	text := func(k string) string {
		a, ok := o.text(k)
		if !ok || ov[k] != merged[k] {
			a = ""
		}
		c, ok := t.text(k)
		if !ok || tv[k] != merged[k] {
			c = ""
		}
		switch {
		case a == "":
			return c
		case c == "" || a < c:
			return a
		}
		return c
	}
	out := &Document{}
	in := map[string]bool{}
	for _, e := range layout.entries {
		if e.Key == "" {
			out.entries = append(out.entries, e)
			continue
		}
		v, ok := merged[e.Key]
		if !ok {
			continue
		}
		in[e.Key] = true
		if v != e.Value {
			e = entry{Key: e.Key, Value: v, Text: text(e.Key)}
		}
		out.entries = append(out.entries, e)
	}
	// Variables the layout lacks go at the end, by name.
	for _, k := range slices.Sorted(maps.Keys(merged)) {
		if in[k] {
			continue
		}
		t := text(k)
		if n := len(out.entries); n > 0 && !strings.HasSuffix(out.entries[n-1].Text, "\n") {
			out.entries[n-1].Text += "\n"
		}
		out.entries = append(out.entries, entry{Key: k, Value: merged[k], Text: t})
	}
	data := out.Bytes()
	if check, err := Parse(data); err != nil || !maps.Equal(check, merged) {
		return nil, false
	}
	return data, true
}
