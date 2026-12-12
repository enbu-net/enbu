package dotenv

import "testing"

func TestExactMergePreservesLayoutOrDeclines(t *testing.T) {
	t.Parallel()
	for _, suffix := range []string{"# comment\n", "\n", "\r\n", "# no newline"} {
		for _, pair := range [][2]string{{"", suffix}, {suffix, ""}} {
			base := []byte("A=one\n" + pair[0])
			layout := []byte("A=one\n" + pair[1])
			value := []byte("A=two\n" + pair[0])
			for _, order := range [][2][]byte{{layout, value}, {value, layout}} {
				got, ok := MergeExact(base, order[0], order[1])
				if ok && string(got) != "A=two\n"+pair[1] {
					t.Fatalf("lost layout %q in %q", pair, got)
				}
			}
		}
	}
}
