package dotenv

import (
	"bytes"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"unicode/utf16"
)

func TestParse(t *testing.T) {
	t.Parallel()
	input := []byte("\ufeff# comment\r\nexport A = unquoted # note\r\nB='  literal $A # \\n  '\nC=\"quote\\\" slash\\\\ newline\\n cr\\r tab\\t dollar\\$\" # note\nD=abc#def\nEMPTY=\nMULTI='first\nsecond'\n")
	want := map[string]string{"A": "unquoted", "B": "  literal $A # \\n  ", "C": "quote\" slash\\ newline\n cr\r tab\t dollar$", "D": "abc#def", "EMPTY": "", "MULTI": "first\nsecond"}
	got, err := Parse(input)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Parse = %#v, want %#v", got, want)
	}
	for _, empty := range [][]byte{nil, []byte("# only a comment\n \t\r\n")} {
		got, err := Parse(empty)
		if err != nil || got == nil || len(got) != 0 {
			t.Fatalf("empty parse = %#v, %v", got, err)
		}
	}
}

func TestFormat(t *testing.T) {
	t.Parallel()
	got, err := Format(map[string]string{"B_KEY": "val2", "A_KEY": `he said "hi" \ $HOME`, "MSG": "こんにちは"})
	if err != nil {
		t.Fatal(err)
	}
	want := "A_KEY=\"he said \\\"hi\\\" \\\\ \\$HOME\"\nB_KEY=\"val2\"\nMSG=\"こんにちは\"\n"
	if string(got) != want {
		t.Fatalf("Format = %q, want %q", got, want)
	}
	if empty, err := Format(nil); err != nil || len(empty) != 0 {
		t.Fatalf("empty Format = %q, %v", empty, err)
	}
	tooMany := map[string]string{}
	for i := range MaxEntries + 1 {
		tooMany[fmt.Sprintf("K%d", i)] = ""
	}
	for name, secrets := range map[string]map[string]string{
		"newline key":   {"A\nB": "x"},
		"equals key":    {"A=B": "x"},
		"space key":     {"A B": "x"},
		"comment key":   {"#x": "x"},
		"dash key":      {"A-B": "x"},
		"empty key":     {"": "x"},
		"long key":      {"A" + strings.Repeat("B", MaxKeyBytes): "x"},
		"NUL value":     {"A": "a\x00b"},
		"invalid UTF-8": {"A": "\xff"},
		"too many":      tooMany,
		"too large":     {"A": strings.Repeat("x", MaxBytes)},
	} {
		if _, err := Format(secrets); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: Format error = %v, want ErrInvalid", name, err)
		}
	}
}

func TestRoundTripPreservesValues(t *testing.T) {
	t.Parallel()
	want := map[string]string{"EMPTY": "", "UNICODE": "e\u0301 日本語", "こんにちは": "Hello", "e\u0301_name": "combined", "QUOTES": "'\"\\", "LINES": "\r\n\t", "LITERAL": "${HOME} $(touch /tmp/never) `never` # text", "SPACES": "  abc  "}
	encoded, err := Format(want)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Parse(encoded)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("round trip = %#v, want %#v", got, want)
	}
	if !bytes.HasPrefix(encoded, []byte("EMPTY=\"\"\n")) {
		t.Fatal("keys are not sorted")
	}
}

func TestParseRejectsInvalidInput(t *testing.T) {
	t.Parallel()
	for name, data := range map[string][]byte{
		"missing equals": []byte("A"),
		"empty key":      []byte("=value"),
		"invalid name":   []byte("A-B=value"),
		"numeric name":   []byte("1A=value"),
		"duplicate":      []byte("A=x\nA=y"),
		"unterminated":   []byte("A='value"),
		"trailing data":  []byte("A='value' garbage"),
		"bad escape":     []byte("A=\"\\q\""),
		"NUL":            []byte("A=a\x00b"),
		"UTF8":           {'A', '=', 0xff},
		"oversized":      bytes.Repeat([]byte{'x'}, MaxBytes+1),
		"long key":       []byte(strings.Repeat("A", MaxKeyBytes+1) + "=value"),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			if _, err := Parse(data); !errors.Is(err, ErrInvalid) {
				t.Fatalf("Parse error = %v", err)
			}
		})
	}
	var many strings.Builder
	for i := range MaxEntries + 1 {
		fmt.Fprintf(&many, "K%d=value\n", i)
	}
	if _, err := Parse([]byte(many.String())); !errors.Is(err, ErrInvalid) {
		t.Fatalf("entry limit: %v", err)
	}
}

func FuzzRoundTrip(f *testing.F) {
	f.Add([]byte("A=\"quoted\\nvalue\"\n"))
	f.Add([]byte("A=${HOME}\n"))
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, data []byte) {
		secrets, err := Parse(data)
		if err != nil {
			return
		}
		formatted, err := Format(secrets)
		if err != nil {
			t.Fatal(err)
		}
		got, err := Parse(formatted)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, secrets) {
			t.Fatal("round trip changed values")
		}
	})
}

// Windows PowerShell 5.1 writes UTF-16 with a byte order mark for > and
// Out-File; such a file imports like its UTF-8 twin, Japanese included.
func TestParseUTF16WithByteOrderMark(t *testing.T) {
	t.Parallel()
	text := "# コメント\r\nGREETING=\"こんにちは 世界\"\r\nKEY='🔑'\r\n"
	want := map[string]string{"GREETING": "こんにちは 世界", "KEY": "🔑"}
	encode := func(bigEndian bool) []byte {
		units := utf16.Encode([]rune("\ufeff" + text))
		out := make([]byte, 0, 2*len(units))
		for _, u := range units {
			if bigEndian {
				out = append(out, byte(u>>8), byte(u))
			} else {
				out = append(out, byte(u), byte(u>>8))
			}
		}
		return out
	}
	for _, bigEndian := range []bool{false, true} {
		got, err := Parse(encode(bigEndian))
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("big endian %v: Parse = %#v, %v", bigEndian, got, err)
		}
	}
	// Malformed UTF-16 is refused instead of storing U+FFFD in a secret.
	for name, bad := range map[string][]byte{
		"odd length LE":       {0xff, 0xfe, 'A', 0, '=', 0, 'x', 0, 'y'},
		"odd length BE":       {0xfe, 0xff, 0, 'A', 0, '=', 0, 'x', 0},
		"lone high LE":        {0xff, 0xfe, 'A', 0, '=', 0, 0x3d, 0xd8},
		"lone high BE":        {0xfe, 0xff, 0, 'A', 0, '=', 0xd8, 0x3d},
		"high then letter LE": {0xff, 0xfe, 'A', 0, '=', 0, 0x3d, 0xd8, 'x', 0},
		"lone low LE":         {0xff, 0xfe, 'A', 0, '=', 0, 0x11, 0xdc, 'x', 0},
		"lone low BE":         {0xfe, 0xff, 0, 'A', 0, '=', 0xdc, 0x11, 0, 'x'},
	} {
		if _, err := Parse(bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Without a byte order mark, UTF-16 is not guessed at.
	if _, err := Parse(encode(false)[2:]); !errors.Is(err, ErrInvalid) {
		t.Fatalf("UTF-16 without a mark: %v", err)
	}
	// Shift_JIS (こんにちは) is not UTF-8 and is refused, not stored garbled.
	if _, err := Parse([]byte("A=\x82\xb1\x82\xf1\x82\xc9\x82\xbf\x82\xcd\n")); !errors.Is(err, ErrInvalid) {
		t.Fatalf("Shift_JIS: %v", err)
	}
}
