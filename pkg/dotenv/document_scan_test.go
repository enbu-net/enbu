package dotenv

import (
	"bytes"
	"errors"
	"maps"
	"testing"
)

func TestDocumentScanPreservesBoundarySpans(t *testing.T) {
	t.Parallel()
	source := []byte("\xef\xbb\xbf # first\r\n\t\n  A='multi\nline' # kept\r\n\r\n\tB=plain # comment\n \t# last")
	doc, err := ParseDocument(source)
	if err != nil {
		t.Fatal(err)
	}
	want := []entry{
		{Text: "\xef\xbb\xbf # first\r\n\t\n"},
		{Key: "A", Value: "multi\nline", Text: "  A='multi\nline' # kept\r\n"},
		{Text: "\r\n"},
		{Key: "B", Value: "plain", Text: "\tB=plain # comment\n"},
		{Text: " \t# last"},
	}
	if len(doc.entries) != len(want) {
		t.Fatalf("entries = %d, want %d", len(doc.entries), len(want))
	}
	for i, e := range want {
		if doc.entries[i] != e {
			t.Fatalf("entry %d does not match the original span", i)
		}
	}
	values, err := Parse(source)
	if err != nil || !maps.Equal(doc.Values(), values) || !bytes.Equal(doc.Bytes(), source) {
		t.Fatal("document differs from Parse or the original bytes", err)
	}
}

func TestDocumentScanRejectsInvalidAssignments(t *testing.T) {
	t.Parallel()
	for _, source := range []string{"A=1\nA=2", "A=1\n\ufeff# not a leading BOM", "A='missing", "A=1\n\x00", "A=\"value\" trailing"} {
		_, parseErr := Parse([]byte(source))
		_, docErr := ParseDocument([]byte(source))
		if !errors.Is(parseErr, ErrInvalid) || !errors.Is(docErr, ErrInvalid) || parseErr.Error() != docErr.Error() {
			t.Fatalf("mismatched rejection: %v / %v", parseErr, docErr)
		}
	}
}
