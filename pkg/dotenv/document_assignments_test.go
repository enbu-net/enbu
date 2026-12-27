package dotenv

import (
	"bytes"
	"fmt"
	"maps"
	"strings"
	"testing"
)

func assignmentCorpus(rows int) []byte {
	var out strings.Builder
	for i := range rows {
		switch i % 4 {
		case 0:
			_, _ = fmt.Fprintf(&out, "  export K%d = \"a\\n\\$b\"  # keep\r\n", i)
		case 1:
			_, _ = fmt.Fprintf(&out, "# header\r\n\r\nK%d='first\nsecond'\n", i)
		case 2:
			_, _ = fmt.Fprintf(&out, "K%d = plain value # comment\n", i)
		default:
			_, _ = fmt.Fprintf(&out, "鍵%d=値\r\n", i)
		}
	}
	return []byte(out.String())
}

func TestParseDocumentAssignmentLayout(t *testing.T) {
	t.Parallel()
	raw := assignmentCorpus(MaxEntries)
	for _, bom := range [][]byte{nil, {0xef, 0xbb, 0xbf}, {0xff, 0xfe}, {0xfe, 0xff}} {
		source := encodeLike(bom, raw)
		expected, err := Parse(source)
		if err != nil {
			t.Fatal(err)
		}
		doc, err := ParseDocument(source)
		if err != nil {
			t.Fatal(err)
		}
		decoded, err := Text(source)
		if err != nil {
			t.Fatal(err)
		}
		if !maps.Equal(doc.Values(), expected) || len(expected) != MaxEntries || !bytes.Equal(doc.Bytes(), decoded) {
			t.Fatal("document lost values or layout")
		}
	}
}

func TestParseDocumentAssignmentAllocations(t *testing.T) { //nolint:paralleltest // AllocsPerRun requires serial tests and temporarily changes GOMAXPROCS.
	source := assignmentCorpus(MaxEntries)
	allocations := testing.AllocsPerRun(1, func() {
		if _, err := ParseDocument(source); err != nil {
			panic(err)
		}
	})
	// Allow map/slice growth and quoted value parsing, but not the old
	// one-entry map allocation for every assignment.
	if allocations > 12000 {
		t.Fatalf("allocations for %d assignments: %.0f, want at most 12000", MaxEntries, allocations)
	}
}

func BenchmarkParseDocumentAssignments(b *testing.B) {
	for _, rows := range []int{256, MaxEntries} {
		b.Run(fmt.Sprint(rows), func(b *testing.B) {
			source := assignmentCorpus(rows)
			b.SetBytes(int64(len(source)))
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				if _, err := ParseDocument(source); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
