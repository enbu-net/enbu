package merge

import (
	"strings"
	"testing"
)

func TestText(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, base, ours, theirs, want string
		ok                             bool
	}{
		{"neighboring lines", "A=1\nB=2\nC=3\n", "A=9\nB=2\nC=3\n", "A=1\nB=8\nC=3\n", "A=9\nB=8\nC=3\n", true},
		{"far apart", "A=1\nB=2\nC=3\nD=4\n", "A=9\nB=2\nC=3\nD=4\n", "A=1\nB=2\nC=3\nD=7\n", "A=9\nB=2\nC=3\nD=7\n", true},
		{"one side adds at end", "A=1\n", "A=1\n", "A=1\nB=2\n", "A=1\nB=2\n", true},
		{"both add apart", "# top\nA=1\nB=2\n", "X=0\n# top\nA=1\nB=2\n", "# top\nA=1\nB=2\nC=3\n", "X=0\n# top\nA=1\nB=2\nC=3\n", true},
		{"same change", "A=1\n", "A=2\n", "A=2\n", "A=2\n", true},
		{"one side deletes a line", "A=1\nB=2\nC=3\nD=4\n", "A=1\nC=3\nD=4\n", "A=1\nB=2\nC=3\nD=5\n", "A=1\nC=3\nD=5\n", true},
		{"delete next to a change", "A=1\nB=2\nC=3\n", "A=1\nC=3\n", "A=1\nB=2\nC=4\n", "", false},
		{"no trailing newline", "A=1\nB=2", "A=1\nB=3", "A=0\nB=2", "A=0\nB=3", true},
		{"same line differently", "A=1\n", "A=2\n", "A=3\n", "", false},
		{"both add at the same place", "A=1\n", "A=1\nB=2\n", "A=1\nC=3\n", "", false},
		{"binary", "a\x00\xff", "b\x00\xff", "a\x00\xfe", "", false},
	} {
		got, ok := Text(tc.base, tc.ours, tc.theirs)
		if ok != tc.ok || got != tc.want {
			t.Errorf("%s: Text = %q, %v; want %q, %v", tc.name, got, ok, tc.want, tc.ok)
		}
		// The merge is the same whichever side is ours.
		swapped, swappedOK := Text(tc.base, tc.theirs, tc.ours)
		if swappedOK != ok || swapped != got {
			t.Errorf("%s: swapped = %q, %v", tc.name, swapped, swappedOK)
		}
	}
}

func TestTextRefusesHugeFiles(t *testing.T) {
	t.Parallel()
	var b strings.Builder
	for i := range maxTextLines + 1 {
		b.WriteString(strings.Repeat("x", i%7) + "\n")
	}
	base := b.String()
	if _, ok := Text("", base, base+"y\n"); ok {
		t.Fatal("merged a file past the line limit")
	}
}

func TestTextKeepsLargeSharedEndsOutsideTheLineLimit(t *testing.T) {
	t.Parallel()
	shared := strings.Repeat("unchanged\n", maxTextLines+1)
	base := shared + "A=1\nB=2\n" + shared
	ours := shared + "A=9\nB=2\n" + shared
	theirs := shared + "A=1\nB=8\n" + shared
	want := shared + "A=9\nB=8\n" + shared
	if got, ok := Text(base, ours, theirs); !ok || got != want {
		t.Fatalf("Text with large shared ends = %q, %v", got, ok)
	}
}
