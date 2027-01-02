package merge

import (
	"strconv"
	"strings"
	"testing"
)

type lineEdit struct {
	index, kind int
	label       string
}

// The oracle applies edits to the original coordinates. It doesn't use a diff
// or the production merge, and tests both orders of the two contributors.
func edited(rows []string, end string, edits ...lineEdit) string {
	var s strings.Builder
	for i, initial := range rows {
		line := initial + end
		for _, e := range edits {
			if e.index != i {
				continue
			}
			switch e.kind {
			case 0:
				line = e.label + end
			case 1:
				line = e.label + end + line
			case 2:
				line = ""
			}
		}
		s.WriteString(line)
	}
	return s.String()
}

type editStats struct{ checked, offered, conflicts int }

func (s *editStats) exercise(t *testing.T, rows []string, end string) {
	t.Helper()
	base := edited(rows, end)
	for i := range rows {
		for j := range rows {
			for x := range 3 {
				for y := range 3 {
					a, b := lineEdit{i, x, "田中"}, lineEdit{j, y, "山本"}
					left, right := edited(rows, end, a), edited(rows, end, b)
					if left == right {
						continue
					}
					out, ok := SafeText(base, left, right)
					swapped, accepted := SafeText(base, right, left)
					if ok != accepted || out != swapped {
						t.Fatal("asymmetric result")
					}
					if i == j {
						if x == 0 && y == 0 {
							s.conflicts++
							if ok {
								t.Fatal("conflicting replacements accepted")
							}
						}
						continue
					}
					s.checked++
					if !ok {
						continue
					}
					if want := edited(rows, end, a, b); out != want {
						t.Fatalf("base=%q edits=%v and %v got %q want %q", base, a, b, out, want)
					}
					s.offered++
				}
			}
		}
	}
}

func TestSafeTextDistinctEdits(t *testing.T) {
	t.Parallel()
	var s editStats
	for n := 2; n <= 18; n++ {
		rows := make([]string, n)
		for i := range rows {
			rows[i] = "行 " + strconv.Itoa(i)
		}
		s.exercise(t, rows, "\n")
		s.exercise(t, rows, "\r\n")
	}
	t.Logf("distinct lines %+v", s)
	if s.checked != 34884 || s.conflicts != 340 || s.offered < 31824 {
		t.Fatal("lost independent proposals")
	}
}

func TestSafeTextMixedRepeatedEdits(t *testing.T) {
	t.Parallel()
	var s editStats
	for n := 2; n <= 6; n++ {
		for mask := range 1 << n {
			rows := make([]string, n)
			for i := range rows {
				rows[i] = strconv.Itoa(mask >> i & 1)
			}
			s.exercise(t, rows, "\n")
		}
	}
	t.Logf("repeated lines %+v", s)
	if s.checked != 24468 || s.offered == 0 {
		t.Fatal("lost coverage")
	}
}
