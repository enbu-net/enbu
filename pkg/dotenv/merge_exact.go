package dotenv

import (
	"bytes"
	"maps"
	"slices"
	"strings"
)

// MergeExact merges changed assignments in place, keeping the exact text of
// the side that edited each entry. Additions may be appended and deletions
// may remove original assignments when the surrounding layout is preserved.
// Ambiguous layout changes and lossy encodings require review.
func MergeExact(base, left, right []byte) ([]byte, bool) {
	docs := make([]*Document, 0, 3)
	for _, data := range [][]byte{base, left, right} {
		d, err := ParseDocument(data)
		if err != nil || !bytes.Equal(data, d.Bytes()) {
			return nil, false
		}
		docs = append(docs, d)
	}
	b, l, r := docs[0].entries, docs[1].entries, docs[2].entries
	if !slices.Equal(docs[0].Keys(), docs[1].Keys()) || !slices.Equal(docs[0].Keys(), docs[2].Keys()) {
		return mergeKeyChanges(docs[0], docs[1], docs[2])
	}
	var out strings.Builder
	expected := make(map[string]string)
	// Keys excludes comments and blank lines. A different number of
	// layout entries cannot be matched by position without losing text.
	if len(l) != len(b) || len(r) != len(b) {
		return nil, false
	}
	for i, e := range b {
		if l[i].Key != e.Key || r[i].Key != e.Key {
			return nil, false
		}
		var pick entry
		switch {
		case l[i].Text == e.Text:
			pick = r[i]
		case r[i].Text == e.Text || l[i].Text == r[i].Text:
			pick = l[i]
		default:
			return nil, false
		}
		out.WriteString(pick.Text)
		if pick.Key != "" {
			expected[pick.Key] = pick.Value
		}
	}
	return checkedMerge(out.String(), expected)
}

func checkedMerge(text string, expected map[string]string) ([]byte, bool) {
	data := []byte(text)
	parsed, err := Parse(data)
	if err != nil || !maps.Equal(parsed, expected) {
		return nil, false
	}
	return data, true
}

// mergeKeyChanges keeps the base layout. New keys may be appended by either
// editor and removed keys may disappear from their original position.
func mergeKeyChanges(base, left, right *Document) ([]byte, bool) {
	b, l, r := assignments(base), assignments(left), assignments(right)
	if !appendLayout(base, left, b, l) || !appendLayout(base, right, b, r) {
		return nil, false
	}
	var out strings.Builder
	expected := make(map[string]string)
	for _, e := range base.entries {
		if e.Key == "" {
			out.WriteString(e.Text)
			continue
		}
		picked, ok := mergeAssignment(e, l[e.Key], r[e.Key])
		if !ok {
			return nil, false
		}
		if picked.Key != "" {
			out.WriteString(picked.Text)
			expected[picked.Key] = picked.Value
		}
	}
	added := map[string]entry{}
	for _, m := range []map[string]entry{l, r} {
		for k, e := range m {
			if _, ok := b[k]; ok {
				continue
			}
			if prior, ok := added[k]; ok && prior != e {
				return nil, false
			}
			added[k] = e
		}
	}
	for _, k := range slices.Sorted(maps.Keys(added)) {
		e := added[k]
		if out.Len() > 0 && !strings.HasSuffix(out.String(), "\n") {
			return nil, false
		}
		out.WriteString(e.Text)
		expected[k] = e.Value
	}
	return checkedMerge(out.String(), expected)
}

func assignments(d *Document) map[string]entry {
	result := make(map[string]entry)
	for _, e := range d.entries {
		if e.Key != "" {
			result[e.Key] = e
		}
	}
	return result
}

func appendLayout(base, side *Document, original, current map[string]entry) bool {
	layout := make([]entry, 0, len(base.entries))
	for _, e := range base.entries {
		if e.Key == "" {
			layout = append(layout, e)
		} else if v, ok := current[e.Key]; ok {
			layout = append(layout, v)
		}
	}
	if len(side.entries) < len(layout) || !slices.Equal(layout, side.entries[:len(layout)]) {
		return false
	}
	for _, e := range side.entries[len(layout):] {
		if _, exists := original[e.Key]; e.Key == "" || exists {
			return false
		}
	}
	return true
}

func mergeAssignment(b, l, r entry) (entry, bool) {
	switch {
	case l == b:
		return r, true
	case r == b || l == r:
		return l, true
	default:
		return entry{}, false
	}
}
