package dotenv

import (
	"bytes"
	"errors"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestApplyPreservesUntouchedLayoutAndEditedComments(t *testing.T) {
	t.Parallel()
	original := []byte("# example\r\nexport COLOR = 'blue'   # keep\r\nPLAIN=old # keep too\r\nKEEP=literal\r\nREMOVE='gone'\r\n")
	values := map[string]string{"COLOR": "red", "PLAIN": "line\nnext", "KEEP": "literal", "NEW": "literal # value"}
	got, err := Apply(original, []string{"COLOR", "PLAIN", "KEEP", "NEW"}, values)
	if err != nil {
		t.Fatal(err)
	}
	want := []byte("# example\r\nexport COLOR = 'red'   # keep\r\nPLAIN=\"line\\nnext\" # keep too\r\nKEEP=literal\r\nNEW=\"literal # value\"\r\n")
	if !bytes.Equal(got, want) {
		t.Fatalf("layout = %q, want %q", got, want)
	}
}

func TestApplyAppendsWithExistingLineEnding(t *testing.T) {
	t.Parallel()
	got, err := Apply([]byte("# sample\r\nA=1"), []string{"A", "B"}, map[string]string{"A": "1", "B": "2"})
	if err != nil || string(got) != "# sample\r\nA=1\r\nB=\"2\"\r\n" {
		t.Fatalf("unexpected output %q: %v", got, err)
	}
}

func TestApplyKeepsEncodingAndExistingEmptyValues(t *testing.T) {
	t.Parallel()
	for _, bom := range [][]byte{{0xff, 0xfe}, {0xfe, 0xff}, {0xef, 0xbb, 0xbf}} {
		source := encodeLike(bom, []byte("A=\r\nB='old' # comment\r\n"))
		values := map[string]string{"A": "", "B": "色"}
		got, err := Apply(source, []string{"A", "B"}, values)
		if err != nil || !bytes.HasPrefix(got, bom) {
			t.Fatal("original encoding not retained", err)
		}
		parsed, err := Parse(got)
		if err != nil || !reflect.DeepEqual(parsed, values) {
			t.Fatal("encoding did not round-trip", err)
		}
	}
}

func TestApplyQuotesAndKeepsInlineComments(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		source string
		value  string
	}{
		{"A='old' # comment\n", "it's \"quoted\" and uses \\"},
		{"A=old  # comment\n", "\"quoted\" \\"},
		{"A=old    # comment\n", "under # another hash"},
	} {
		got, err := Apply([]byte(tc.source), []string{"A"}, map[string]string{"A": tc.value})
		if err != nil || !bytes.HasSuffix(got, []byte("# comment\n")) {
			t.Fatalf("lost inline comment: %q, %v", got, err)
		}
		parsed, err := Parse(got)
		if err != nil || parsed["A"] != tc.value {
			t.Fatalf("edit did not round trip: %q, %v", got, err)
		}
	}
}

func TestApplyDeleteAllAndRefuseMissingOrder(t *testing.T) {
	t.Parallel()
	source := []byte("# preserved\nA=old\n\nB=old\n")
	got, err := Apply(source, nil, map[string]string{})
	if err != nil || string(got) != "# preserved\n\n" {
		t.Fatalf("delete all: %q, %v", got, err)
	}
	if _, err := Apply(source, []string{"A"}, map[string]string{"NEW": "value"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("missing new-key order: %v", err)
	}
}

func FuzzApplyRoundTrip(f *testing.F) {
	for _, value := range []string{"", "it's \"quoted\" \\", "contains # and\nnewlines", " 色 "} {
		f.Add(value)
	}
	f.Fuzz(func(t *testing.T, value string) {
		if len(value) > 4096 || !utf8.ValidString(value) || strings.ContainsRune(value, 0) {
			t.Skip()
		}
		for _, source := range []string{"A='old' # comment\n", "A=plain # comment\n", "A=\"old\" # comment\n"} {
			values := map[string]string{"A": value, "NEW": value}
			got, err := Apply([]byte(source), []string{"A", "NEW"}, values)
			if err != nil {
				t.Fatal(err)
			}
			parsed, err := Parse(got)
			if err != nil || !reflect.DeepEqual(values, parsed) {
				t.Fatal("edited variables did not round trip")
			}
		}
	})
}

func TestApplyWithOriginsRetainsMixedLayoutAndRenameSwap(t *testing.T) {
	t.Parallel()
	current := []byte("# heading\r\n export A = 'blue' # keep a\nB=\"two\\r\\nlines\"\r\n")
	keys := []string{"B", "A", "C"}
	values := map[string]string{"B": "blue", "A": "two\r\nlines!", "C": "new"}
	output, err := ApplyWithOrigins(current, keys, values, map[string]string{"B": "A", "A": "B"})
	if err != nil {
		t.Fatal(err)
	}
	want := "# heading\r\n export B = 'blue' # keep a\nA=\"two\\r\\nlines!\"\r\nC=\"new\"\r\n"
	if string(output) != want {
		t.Fatalf("renaming mixed-ending rows changed their layout: %q", output)
	}
	for _, origins := range []map[string]string{{"B": "A", "A": "A"}, {"B": "OTHER"}} {
		if _, err := ApplyWithOrigins(current, keys, values, origins); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid origin mapping accepted: %v", err)
		}
	}
}

func TestApplyMaxNewRowsKeepsRequestedOrder(t *testing.T) {
	t.Parallel()
	keys := make([]string, 0, MaxEntries)
	values := make(map[string]string, MaxEntries)
	var expected strings.Builder
	expected.WriteString("# comment\r\n# tail\r\n")
	for i := MaxEntries - 1; i >= 0; i-- {
		key := "K_" + strconv.Itoa(i)
		keys = append(keys, key)
		values[key] = "色\nvalue"
		expected.WriteString(key + "=\"色\\nvalue\"\r\n")
	}
	got, err := Apply([]byte("# comment\r\n# tail"), keys, values)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, []byte(expected.String())) {
		t.Fatal("new rows changed order, escaping, or line ending")
	}
}
