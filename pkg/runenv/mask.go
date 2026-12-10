package runenv

import (
	"bytes"
	"io"
	"slices"
	"strings"
	"sync"
)

// Concealed replaces a secret value in the command's output.
const Concealed = "<concealed by enbu>"

// MinMaskedLength is the shortest value that is masked. Shorter values, such
// as "true" or a port number, appear in ordinary output too often for masking
// to do anything but garble it.
const MinMaskedLength = 6

// MaskedValues are the secret values to conceal, longest first, so a value
// that contains another is replaced whole. Each line of a multi-line value,
// such as a PEM key, is a value too, since commands often print it line by
// line or with other line endings.
func MaskedValues(secrets map[string]string) [][]byte {
	var values [][]byte
	add := func(v string) {
		if len(v) >= MinMaskedLength && !slices.ContainsFunc(values, func(b []byte) bool { return string(b) == v }) {
			values = append(values, []byte(v))
		}
	}
	for _, v := range secrets {
		add(v)
		if strings.ContainsAny(v, "\r\n") {
			for _, line := range strings.FieldsFunc(v, func(r rune) bool { return r == '\r' || r == '\n' }) {
				add(line)
			}
		}
	}
	slices.SortFunc(values, func(a, b []byte) int { return len(b) - len(a) })
	return values
}

// NewMasker returns a writer to w that conceals values, as MaskedValues
// orders them.
func NewMasker(w io.Writer, values [][]byte) *Masker {
	return &Masker{w: w, values: values}
}

// Masker writes through to w with every secret value replaced by concealed.
// It holds back only a trailing part that could begin a value, so output
// reaches w as it is written; Flush writes what is held back at the end.
type Masker struct {
	mu      sync.Mutex
	w       io.Writer
	values  [][]byte
	pending []byte
}

func (m *Masker) Write(p []byte) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pending = append(m.pending, p...)
	out, held := m.conceal(m.pending, false)
	m.pending = append(m.pending[:0], held...)
	if _, err := m.w.Write(out); err != nil {
		return 0, err
	}
	return len(p), nil
}

// Flush writes what is held back, concealing the values in it: no more output
// can complete a longer value.
func (m *Masker) Flush() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.pending) == 0 {
		return nil
	}
	out, _ := m.conceal(m.pending, true)
	m.pending = m.pending[:0]
	_, err := m.w.Write(out)
	return err
}

// conceal returns b with the values replaced, and the end of b that must wait
// for more output because it may begin a value. With final, nothing waits.
func (m *Masker) conceal(b []byte, final bool) (out, held []byte) {
	rest := b
	for {
		i, n := m.firstMatch(rest)
		if i < 0 {
			break
		}
		// A longer value may start here and still be arriving; wait for it.
		if !final && m.beginsLonger(rest[i:], n) {
			return append(out, rest[:i]...), rest[i:]
		}
		out = append(out, rest[:i]...)
		out = append(out, Concealed...)
		rest = rest[i+n:]
	}
	if final {
		return append(out, rest...), nil
	}
	hold := m.prefixLen(rest)
	return append(out, rest[:len(rest)-hold]...), rest[len(rest)-hold:]
}

// firstMatch is the position and length of the earliest value in b, the
// longest one where several start at the same place, or -1.
func (m *Masker) firstMatch(b []byte) (int, int) {
	at, n := -1, 0
	for _, v := range m.values {
		if i := bytes.Index(b, v); i >= 0 && (at < 0 || i < at) {
			at, n = i, len(v)
		}
	}
	return at, n
}

// beginsLonger reports whether b, which starts with a value of length n, is
// also the incomplete start of a longer value.
func (m *Masker) beginsLonger(b []byte, n int) bool {
	for _, v := range m.values {
		if len(v) > n && len(b) < len(v) && bytes.HasPrefix(v, b) {
			return true
		}
	}
	return false
}

// prefixLen is the length of the longest end of b that begins some value.
// For each value it tries only the starts that match the value's first byte,
// earliest (longest) first, so a long value such as a PEM key stays cheap.
func (m *Masker) prefixLen(b []byte) int {
	longest := 0
	for _, v := range m.values {
		for j := max(0, len(b)-len(v)+1); j < len(b)-longest; j++ {
			if b[j] == v[0] && bytes.HasPrefix(v, b[j:]) {
				longest = len(b) - j
				break
			}
		}
	}
	return longest
}
