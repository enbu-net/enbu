package dotenv

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

func TestParseDocumentKeepsLongCommentRuns(t *testing.T) { //nolint:paralleltest // AllocsPerRun requires serial tests and temporarily changes GOMAXPROCS.
	prefix := "\ufeff" + strings.Repeat("# heading\r\n\r\n", 512)
	middle := strings.Repeat("  # middle\n\n", 512)
	suffix := strings.Repeat("# trailing\n", 512) + "# no final newline"
	source := []byte(prefix + "A='one'\r\n" + middle + "B=\"two\"\n" + suffix)
	doc, err := ParseDocument(source)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(doc.Bytes(), source) || len(doc.entries) != 5 {
		t.Fatal("document layout was not preserved")
	}
	layout := doc.Other()
	if len(layout) != 3 || layout[0] != prefix || layout[1] != middle || layout[2] != suffix {
		t.Fatal("comment runs changed")
	}
	if got := doc.Values(); len(got) != 2 || got["A"] != "one" || got["B"] != "two" {
		t.Fatal("assignments changed")
	}
	allocations := testing.AllocsPerRun(1, func() {
		if _, err := ParseDocument(source); err != nil {
			panic(err)
		}
	})
	// Plenty of room for parsing the assignments and growing the entry slice,
	// but not for building a new concatenated string for every comment line.
	if allocations > 128 {
		t.Fatalf("allocations for three comment runs: %.0f, want at most 128", allocations)
	}
}

func BenchmarkParseDocumentComments(b *testing.B) {
	for _, lines := range []int{256, 4096} {
		b.Run(fmt.Sprint(lines), func(b *testing.B) {
			source := []byte(strings.Repeat("# line in a dotenv comment block\n", lines) + "A=value\n")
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
