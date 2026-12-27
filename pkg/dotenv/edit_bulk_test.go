package dotenv

import (
	"bytes"
	"fmt"
	"maps"
	"strings"
	"testing"
)

func bulkValues(n int) ([]string, map[string]string) {
	keys := make([]string, 0, n)
	values := make(map[string]string, n)
	for i := range n {
		key := fmt.Sprintf("KEY_%04d", i)
		keys = append(keys, key)
		values[key] = "色\\quote\"\n$"
	}
	return keys, values
}

func TestApplyBulkAppendsExactly(t *testing.T) {
	t.Parallel()
	keys, values := bulkValues(MaxEntries - 1)
	values["KEEP"] = "old"
	keys = append([]string{"KEEP"}, keys...)
	source := []byte("# kept\r\nKEEP=old")
	got, err := Apply(source, keys, values)
	if err != nil {
		t.Fatal(err)
	}
	canonical, err := Format(values)
	if err != nil {
		t.Fatal(err)
	}
	_, added, ok := strings.Cut(string(canonical), "\n")
	if !ok {
		t.Fatal("missing canonical line")
	}
	want := append([]byte("# kept\r\nKEEP=old\r\n"), []byte(strings.ReplaceAll(added, "\n", "\r\n"))...)
	if !bytes.Equal(got, want) {
		t.Fatal("bulk append changed order or layout")
	}
	parsed, err := Parse(got)
	if err != nil || !maps.Equal(parsed, values) {
		t.Fatal("bulk append failed round trip", err)
	}
}

func BenchmarkApplyBulkAppend(b *testing.B) {
	for _, n := range []int{128, 1024, MaxEntries} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			keys, values := bulkValues(n)
			b.ReportAllocs()
			for b.Loop() {
				if _, err := Apply([]byte("# comment\r\n"), keys, values); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
