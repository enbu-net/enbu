package next

import (
	"errors"
	"testing"
)

func TestCombineByteOrderMark(t *testing.T) {
	t.Parallel()
	const mark = "\ufeff"
	for _, test := range []struct{ base, a, b, want string }{
		{mark + "1\n2\n3\n", mark + "X\n2\n3\n", mark + "1\n2\nY\n", mark + "X\n2\nY\n"},
		// The mark stays first when a line is added in front.
		{mark + "1\n2\n3\n", mark + "0\n1\n2\n3\n", mark + "1\n2\nY\n", mark + "0\n1\n2\nY\n"},
		{"1\n2\n3\n", "X\n2\n3\n", "1\n2\nY\n", "X\n2\nY\n"},
		{mark + "1\n2\n3\n", "X\n2\n3\n", mark + "1\n2\nY\n", ""},
		{"1\n2\n3\n", mark + "X\n2\n3\n", mark + "1\n2\nY\n", ""},
		{mark + mark + "1\n2\n3\n", mark + mark + "X\n2\n3\n", mark + mark + "1\n2\nY\n", ""},
		{"1\n2\n3\n", "X\n2\n3\n", "1\n2\n" + mark + "Y\n", ""},
	} {
		got, err := combine([]byte(test.base), []byte(test.a), []byte(test.b))
		if test.want == "" {
			if !errors.Is(err, ErrConflict) {
				t.Errorf("%q, %q: got %q, %v", test.a, test.b, got, err)
			}
			continue
		}
		if err != nil || string(got) != test.want {
			t.Errorf("%q, %q: got %q, %v", test.a, test.b, got, err)
		}
	}
}
