package dotenv

import (
	"bytes"
	"reflect"
	"testing"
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
