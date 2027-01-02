package merge

import (
	"strings"
	"testing"
)

func TestSafeText(t *testing.T) {
	t.Parallel()
	a := strings.Repeat("A\n", 2)
	b := strings.Repeat("B\n", 2)
	for _, test := range []struct {
		base, left, right, result string
	}{
		{"1\n0\n0\n0\n", "1\n0\n1\n0\n", "0\n0\n0\n1\n", ""},
		{a + "B\nC\n", "X\nA\nB\nC\n", a + "B\nD\n", ""},
		{"A\nB\nC\n", "A\nC\n", "A\nB\nC\nD\n", "A\nC\nD\n"},
		{a + "B\nC\n", a + "B\nC\n", "A\nB\nC\n", "A\nB\nC\n"},
		{"A\n" + b + "C\n", "X\n" + b + "C\n", "A\n" + b + "Y\n", "X\n" + b + "Y\n"},
		{"A\r\nB\r\n", "X\r\nB\r\n", "A\r\nY\r\n", "X\r\nY\r\n"},
	} {
		got, ok := SafeText(test.base, test.left, test.right)
		if got != test.result || ok != (test.result != "") {
			t.Errorf("unexpected offer for %q and %q: %q, %v", test.left, test.right, got, ok)
		}
	}
}

func bitRows(n, bits int) string {
	var s strings.Builder
	for i := range n {
		s.WriteByte(byte('0' + (bits>>i)&1))
		s.WriteByte('\n')
	}
	return s.String()
}

// Fixed positions give an independent oracle for disjoint replacements.
// If an alignment offers a different result, no suggestion is safe.
func TestSafeTextRepeatedRows(t *testing.T) {
	t.Parallel()
	total, offered := 0, 0
	for n := 2; n <= 7; n++ {
		texts := make([]string, 1<<n)
		for k := range texts {
			texts[k] = bitRows(n, k)
		}
		for x := 1; x < len(texts); x++ {
			for y := 1; y < len(texts); y++ {
				if x&y != 0 {
					continue
				}
				for i, base := range texts {
					total++
					result, ok := SafeText(base, texts[i^x], texts[i^y])
					if ok {
						offered++
						if result != texts[i^x^y] {
							t.Fatalf("wrong position: %d lines, initial=%b, masks=%b / %b", n, i, x, y)
						}
					}
				}
			}
		}
	}
	if total != 292488 || offered == 0 {
		t.Fatal("coverage", total, offered)
	}
	t.Logf("checked=%d offered=%d held=%d", total, offered, total-offered)
}
