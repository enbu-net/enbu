package dotenv

import (
	"errors"
	"strings"
	"testing"
)

func TestFormatValidationMatchesCanonicalOutput(t *testing.T) {
	t.Parallel()
	values := []map[string]string{
		nil, {}, {"A": ""}, {"A": "日本語😀\r\n\t\\\"$"}, {"A": "a", "B": "\x00"},
		{"KEY-X": "value"}, {"A": "\xff"}, {"A": strings.Repeat("x", MaxBytes-5)},
		{"A": strings.Repeat("x", MaxBytes-4)},
		{"A": strings.Repeat("x", MaxBytes-12) + "\n", "B": ""},
		{"A": strings.Repeat("x", MaxBytes-11) + "\n", "B": ""},
	}
	keys, many := bulkValues(MaxEntries)
	values = append(values, many)
	tooMany := make(map[string]string, len(many)+1)
	for k, v := range many {
		tooMany[k] = v
	}
	tooMany[keys[0]+"_EXTRA"] = "x"
	values = append(values, tooMany)
	for i, secrets := range values {
		_, want := Format(secrets)
		got := validateFormat(secrets)
		if (want == nil) != (got == nil) || want != nil && (!errors.Is(got, ErrInvalid) || got.Error() != want.Error()) {
			t.Fatalf("case %d: validation = %v, Format = %v", i, got, want)
		}
	}
}

func TestFormatSizeCountsEscapeExpansion(t *testing.T) {
	t.Parallel()
	s := formatSize{bytes: MaxBytes - 4}
	if _, err := escaper.WriteString(&s, "\n$"); err != nil || s.bytes != MaxBytes {
		t.Fatalf("exactly fitting escaped bytes: %d %v", s.bytes, err)
	}
	if _, err := escaper.WriteString(&s, "x"); !errors.Is(err, ErrInvalid) {
		t.Fatal("over-limit escaped output was accepted", err)
	}
}
