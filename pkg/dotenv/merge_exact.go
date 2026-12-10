package dotenv

import (
	"bytes"
	"maps"
	"strings"
)

// MergeExact merges changed assignments in place, keeping the exact text of
// the side that edited each entry. Both sides must keep the base layout. A
// layout change, an ambiguous assignment or a lossy encoding requires review.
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
	if len(b) != len(l) || len(b) != len(r) {
		return nil, false
	}
	var out strings.Builder
	expected := make(map[string]string)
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
	data := []byte(out.String())
	parsed, err := Parse(data)
	if err != nil || !maps.Equal(parsed, expected) {
		return nil, false
	}
	return data, true
}
