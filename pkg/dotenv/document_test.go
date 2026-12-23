package dotenv

import (
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestDocumentKeepsLayout(t *testing.T) {
	t.Parallel()
	src := "# database\nDB_URL=postgres://x # local\n\nexport TOKEN='a b'\nMULTI=\"line1\nline2\"\nLAST=1"
	doc, err := ParseDocument([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if got := string(doc.Bytes()); got != src {
		t.Fatalf("round trip = %q", got)
	}
	if !slices.Equal(doc.Keys(), []string{"DB_URL", "TOKEN", "MULTI", "LAST"}) {
		t.Fatalf("keys = %v", doc.Keys())
	}
	if v := doc.Values(); v["MULTI"] != "line1\nline2" || v["TOKEN"] != "a b" || v["DB_URL"] != "postgres://x" {
		t.Fatalf("values = %v", v)
	}
	if err := doc.Set("TOKEN", "new"); err != nil {
		t.Fatal(err)
	}
	if err := doc.Set("ADDED", "x"); err != nil {
		t.Fatal(err)
	}
	doc.Unset("MULTI")
	want := "# database\nDB_URL=postgres://x # local\n\nTOKEN=\"new\"\nLAST=1\nADDED=\"x\"\n"
	if got := string(doc.Bytes()); got != want {
		t.Fatalf("after edits = %q, want %q", got, want)
	}
	if _, err := Parse(doc.Bytes()); err != nil {
		t.Fatalf("edited document does not parse: %v", err)
	}
	if !slices.Equal(doc.Other(), []string{"# database\n", "\n"}) {
		t.Fatalf("other = %q", doc.Other())
	}
}

func TestParseDocumentRefusesWhatParseRefuses(t *testing.T) {
	t.Parallel()
	if _, err := ParseDocument([]byte("not an assignment\n")); err == nil {
		t.Fatal("accepted an invalid file")
	}
}

func TestMerge(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, base, ours, theirs, want string
		ok                             bool
	}{
		{"both add at the end", "A=1\n", "A=1\nB=2\n", "A=1\nC=3\n", "A=1\nB=2\nC=3\n", true},
		{"add and change", "# x\nA=1\nB=2\n", "# x\nA=9\nB=2\n", "# x\nA=1\nB=2\nC=3\n", "# x\nA=9\nB=2\nC=3\n", true},
		{"delete and add", "A=1\nB=2\n", "B=2\n", "A=1\nB=2\nC=3\n", "B=2\nC=3\n", true},
		{"theirs changed a comment", "# x\nA=1\n", "# x\nA=1\nB=2\n", "# y\nA=1\n", "# y\nA=1\nB=2\n", true},
		{"no newline at the end", "A=1", "A=1\nB=2", "A=1\nC=3", "A=1\nB=2\nC=3", true},
		{"same variable differently", "A=1\n", "A=2\n", "A=3\n", "", false},
		{"both changed comments", "# x\nA=1\n", "# y\nA=1\n", "# z\nA=1\n", "", false},
		{"not a .env", "A=1\n", "A=1\nnope\n", "A=1\nB=2\n", "", false},
	} {
		got, ok := Merge([]byte(tc.base), []byte(tc.ours), []byte(tc.theirs))
		if ok != tc.ok || string(got) != tc.want {
			t.Errorf("%s: Merge = %q, %v; want %q, %v", tc.name, got, ok, tc.want, tc.ok)
		}
		swapped, swappedOK := Merge([]byte(tc.base), []byte(tc.theirs), []byte(tc.ours))
		if swappedOK != ok || string(swapped) != string(got) {
			t.Errorf("%s: swapped = %q, %v", tc.name, swapped, swappedOK)
		}
		if ok {
			if _, err := Parse(got); err != nil {
				t.Errorf("%s: merged file does not parse: %v", tc.name, err)
			}
		}
	}
}

func TestMergeKeepingOurs(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, base, ours, theirs, want string
		ok                             bool
	}{
		{"same variable differently", "A=1\nB=1\n", "A=2\nB=1\n", "A=3\nB=1\nC=3\n", "A=2\nB=1\nC=3\n", true},
		{"theirs alone changed one", "A=1\nB=1\n", "A=2\nB=1\n", "A=3\nB=9\n", "A=2\nB=9\n", true},
		{"both changed comments", "# x\nA=1\n", "# y\nA=1\n", "# z\nA=1\nB=2\n", "# y\nA=1\nB=2\n", true},
		{"ours removed what theirs changed", "A=1\nB=1\n", "B=1\n", "A=2\nB=1\n", "B=1\n", true},
		{"not a key-value file", "A=1\n", "A=1\nnope\n", "A=2\n", "", false},
	} {
		got, ok := MergeKeepingOurs([]byte(tc.base), []byte(tc.ours), []byte(tc.theirs))
		if ok != tc.ok || string(got) != tc.want {
			t.Errorf("%s: MergeKeepingOurs = %q, %v; want %q, %v", tc.name, got, ok, tc.want, tc.ok)
		}
	}
}

func TestMergeMaxDisjointEditsPreservesEachAssignmentText(t *testing.T) {
	t.Parallel()
	var base, ours, theirs, expected strings.Builder
	for i := 0; i < MaxEntries; i++ {
		key := "K_" + strconv.Itoa(i)
		plain := key + "=base\n"
		base.WriteString(plain)
		if i%2 == 0 {
			edited := "export " + key + " = 'ours'  # keep\n"
			ours.WriteString(edited)
			theirs.WriteString(plain)
			expected.WriteString(edited)
		} else {
			edited := key + " = \"theirs\"\n"
			ours.WriteString(plain)
			theirs.WriteString(edited)
			expected.WriteString(edited)
		}
	}
	got, ok := Merge([]byte(base.String()), []byte(ours.String()), []byte(theirs.String()))
	if !ok || string(got) != expected.String() {
		t.Fatal("disjoint edits did not preserve the changed assignment text")
	}
}
