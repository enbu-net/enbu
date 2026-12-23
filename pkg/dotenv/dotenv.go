// Package dotenv parses and renders .env files.
package dotenv

import (
	"bytes"
	"errors"
	"fmt"
	"sort"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

const (
	MaxBytes    = 16 * 1024 * 1024
	MaxEntries  = 4096
	MaxKeyBytes = 1024
)

var (
	ErrInvalid = errors.New("invalid dotenv")
	escaper    = strings.NewReplacer("\\", "\\\\", "\"", "\\\"", "\n", "\\n", "\r", "\\r", "\t", "\\t", "$", "\\$")
)

// ValidName reports whether name can be written as a dotenv variable name: a
// letter or underscore, then letters, numbers, marks or underscores. It runs on
// every key of every revision read, so it is a loop rather than a regexp.
func ValidName(name string) bool {
	if name == "" || len(name) > MaxKeyBytes {
		return false
	}
	for i, r := range name {
		ok := r == '_' || unicode.IsLetter(r) || i > 0 && (unicode.IsNumber(r) || unicode.IsMark(r))
		if !ok {
			return false
		}
	}
	return true
}

// Parse accepts assignments, optional export, comments, and single/double
// quoted values (including multiline values). Double quotes support \\, \" and
// escaped n/r/t/$; unquoted and single-quoted values remain literal.
// It never performs variable expansion, reads the environment, or executes code.
// Duplicate keys are rejected rather than silently overwriting a secret.
//
// The text is UTF-8, or UTF-16 with a byte order mark: what Windows
// PowerShell 5.1 writes with > or Out-File.
func Parse(data []byte) (map[string]string, error) {
	text, err := decode(data)
	if err != nil {
		return nil, err
	}
	secrets := map[string]string{}
	for rest := text; ; {
		rest = strings.TrimLeft(rest, " \t\r\n")
		if rest == "" {
			return secrets, nil
		}
		if rest[0] == '#' {
			_, rest, _ = strings.Cut(rest, "\n")
			continue
		}
		var key, value string
		if key, value, rest, err = parseAssignment(rest); err != nil {
			return nil, err
		}
		if _, exists := secrets[key]; exists {
			return nil, fmt.Errorf("%w: duplicate variable", ErrInvalid)
		}
		secrets[key] = value
		if len(secrets) > MaxEntries {
			return nil, fmt.Errorf("%w: too many entries", ErrInvalid)
		}
	}
}

// decode returns data as text Parse reads: bounded, UTF-8 without NUL, and
// without a byte order mark.
func decode(data []byte) (string, error) {
	if len(data) > MaxBytes {
		return "", ErrInvalid
	}
	data, err := Text(data)
	if err != nil {
		return "", err
	}
	if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return "", ErrInvalid
	}
	return strings.TrimPrefix(string(data), "\ufeff"), nil
}

// parseAssignment reads one `[export] KEY=value` from the start of rest and
// returns what follows it.
func parseAssignment(rest string) (key, value, after string, err error) {
	if strings.HasPrefix(rest, "export ") || strings.HasPrefix(rest, "export\t") {
		rest = strings.TrimLeft(rest[len("export"):], " \t")
	}
	line, _, _ := strings.Cut(rest, "\n")
	equals := strings.IndexByte(line, '=')
	if equals < 0 {
		return "", "", "", fmt.Errorf("%w: expected assignment", ErrInvalid)
	}
	key = strings.TrimSpace(rest[:equals])
	if !ValidName(key) {
		return "", "", "", fmt.Errorf("%w: invalid variable name", ErrInvalid)
	}
	rest = strings.TrimLeft(rest[equals+1:], " \t")
	if rest != "" && (rest[0] == '\'' || rest[0] == '"') {
		value, after, err = parseQuotedValue(rest)
		return key, value, after, err
	}
	value, after, _ = strings.Cut(rest, "\n")
	return key, unquotedValue(value), after, nil
}

// parseQuotedValue reads a quoted value and the rest of its line, where only
// whitespace or a comment may follow the closing quote.
func parseQuotedValue(rest string) (value, after string, err error) {
	value, rest, err = parseQuoted(rest)
	if err != nil {
		return "", "", err
	}
	tail, after, _ := strings.Cut(rest, "\n")
	tail = strings.TrimSpace(tail)
	if tail != "" && tail[0] != '#' {
		return "", "", fmt.Errorf("%w: trailing quoted value data", ErrInvalid)
	}
	return value, after, nil
}

// unquotedValue is a line's value up to a comment: a # at its start or after
// whitespace.
func unquotedValue(value string) string {
	return strings.TrimSpace(value[:commentOffset(value)])
}

func commentOffset(value string) int {
	for i := range len(value) {
		if value[i] == '#' && (i == 0 || value[i-1] == ' ' || value[i-1] == '\t') {
			return i
		}
	}
	return len(value)
}

func parseQuoted(text string) (string, string, error) {
	quote := text[0]
	var value strings.Builder
	for i := 1; i < len(text); i++ {
		b := text[i]
		if b == quote {
			return value.String(), text[i+1:], nil
		}
		if quote == '"' && b == '\\' {
			i++
			if i == len(text) {
				break
			}
			switch text[i] {
			case 'n':
				b = '\n'
			case 'r':
				b = '\r'
			case 't':
				b = '\t'
			case '\\', '"', '$':
				b = text[i]
			default:
				return "", "", fmt.Errorf("%w: unsupported escape", ErrInvalid)
			}
		}
		value.WriteByte(b)
	}
	return "", "", fmt.Errorf("%w: unterminated quoted value", ErrInvalid)
}

// Format renders sorted, double-quoted assignments that Parse reads back. It
// refuses secrets Parse would reject, so a written file can always be read again.
func Format(secrets map[string]string) ([]byte, error) {
	if len(secrets) > MaxEntries {
		return nil, fmt.Errorf("%w: too many entries", ErrInvalid)
	}
	keys := make([]string, 0, len(secrets))
	for key, value := range secrets {
		if !ValidName(key) {
			return nil, fmt.Errorf("%w: invalid variable name", ErrInvalid)
		}
		if !utf8.ValidString(value) || strings.IndexByte(value, 0) >= 0 {
			return nil, fmt.Errorf("%w: invalid value", ErrInvalid)
		}
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var result strings.Builder
	for _, key := range keys {
		writeAssignment(&result, key, secrets[key], "\n")
		if result.Len() > MaxBytes {
			return nil, fmt.Errorf("%w: output too large", ErrInvalid)
		}
	}
	return []byte(result.String()), nil
}

// writeAssignment writes the canonical representation of a validated key/value.
func writeAssignment(result *strings.Builder, key, value, lineEnd string) {
	result.WriteString(key)
	result.WriteString("=\"")
	_, _ = escaper.WriteString(result, value)
	result.WriteString("\"")
	result.WriteString(lineEnd)
}

// Text returns a dotenv file's content as UTF-8: UTF-16 that starts with a
// byte order mark is converted, anything else is returned as it is. Malformed
// UTF-16 (an odd length or an unpaired surrogate) is ErrInvalid, so a secret
// is never stored with a replacement character in place of what was there.
func Text(data []byte) ([]byte, error) {
	var order func([]byte) uint16
	switch {
	case bytes.HasPrefix(data, []byte{0xff, 0xfe}):
		order = func(b []byte) uint16 { return uint16(b[0]) | uint16(b[1])<<8 }
	case bytes.HasPrefix(data, []byte{0xfe, 0xff}):
		order = func(b []byte) uint16 { return uint16(b[1]) | uint16(b[0])<<8 }
	default:
		return data, nil
	}
	if len(data)%2 != 0 {
		return nil, fmt.Errorf("%w: incomplete UTF-16", ErrInvalid)
	}
	var out strings.Builder
	for i := 2; i < len(data); i += 2 {
		u := rune(order(data[i:]))
		if utf16.IsSurrogate(u) {
			if i+3 >= len(data) {
				return nil, fmt.Errorf("%w: unpaired UTF-16 surrogate", ErrInvalid)
			}
			r := utf16.DecodeRune(u, rune(order(data[i+2:])))
			if r == utf8.RuneError {
				return nil, fmt.Errorf("%w: unpaired UTF-16 surrogate", ErrInvalid)
			}
			out.WriteRune(r)
			i += 2
			continue
		}
		out.WriteRune(u)
	}
	return []byte(out.String()), nil
}
