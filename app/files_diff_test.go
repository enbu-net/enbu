package app

import (
	"slices"
	"testing"
)

// A forced push overrides only the variables both sides changed: a variable
// someone else added stays.
func TestForcedPushKeepsTheOtherSidesOwnChanges(t *testing.T) {
	t.Parallel()
	alice, bob := pushPair(t)
	writeHere(t, alice, ".env", "KEY=alice\nADDED=by-alice\n")
	if _, err := alice.PushFiles(bg, Env("default"), PushOptions{}); err != nil {
		t.Fatal(err)
	}
	writeHere(t, bob, ".env", "KEY=bob\n")
	diffs, err := bob.DiffFiles(bg, "default", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(diffs) != 1 || !diffs[0].KeyValue || diffs[0].State != FileDiverged {
		t.Fatalf("diffs = %+v", diffs)
	}
	want := []VariableChange{
		{Name: "ADDED", There: ChangeAdded},
		{Name: "KEY", Here: ChangeChanged, There: ChangeChanged, Conflict: true},
	}
	if !slices.Equal(diffs[0].Variables, want) {
		t.Fatalf("variables = %+v", diffs[0].Variables)
	}
	if _, err := bob.PushFiles(bg, Env("default"), PushOptions{Force: true}); err != nil {
		t.Fatal(err)
	}
	got := listOK(t, alice)
	if got["KEY"] != "bob" || got["ADDED"] != "by-alice" {
		t.Fatalf("variables after a forced push = %v", got)
	}
}

// Without an earlier version, both sides only differ; a file that is not
// key-value is compared by line.
func TestDiffFilesWithoutBaseAndByLine(t *testing.T) {
	t.Parallel()
	alice, bob := pushPair(t)
	writeHere(t, alice, "notes.txt", "one\ntwo\nthree\n")
	if _, err := alice.PushFiles(bg, Env("default"), PushOptions{Paths: []string{"notes.txt"}}); err != nil {
		t.Fatal(err)
	}
	writeHere(t, bob, "notes.txt", "one\n2\nthree\n")
	diffs, err := bob.DiffFiles(bg, "default", []string{"notes.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if len(diffs) != 1 || diffs[0].KeyValue || diffs[0].HereLines != 2 || diffs[0].ThereLines != 2 {
		t.Fatalf("diffs = %+v", diffs)
	}
	if got := diffVariables(nil, false, map[string]string{"A": "1"}, map[string]string{"A": "2", "B": "x"}); len(got) != 2 || got[0].Here != ChangeDiffers {
		t.Fatalf("diffVariables without base = %+v", got)
	}
}

func TestChangedLines(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		a, b string
		want int
	}{
		{"a\nb\n", "a\nb\n", 0},
		{"a\nb\n", "a\nc\n", 2},
		{"a\n", "a\nb\n", 1},
	} {
		if got := changedLines(tc.a, tc.b); got != tc.want {
			t.Errorf("changedLines(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}
