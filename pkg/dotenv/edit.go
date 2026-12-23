package dotenv

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"maps"
	"strings"
	"unicode/utf16"
)

// Apply edits the existing document instead of reserializing it as a map.
// Row order affects only new assignments. Existing entries keep their layout.
func Apply(data []byte, keys []string, values map[string]string) ([]byte, error) {
	return ApplyWithOrigins(data, keys, values, nil)
}

// ApplyWithOrigins takes final names mapped to the original rows they edit.
// An empty mapping means every row is new; nil treats unchanged names as origins.
func ApplyWithOrigins(data []byte, keys []string, values, origins map[string]string) ([]byte, error) {
	if err := validateFormat(values); err != nil {
		return nil, err
	}
	doc, err := ParseDocument(data)
	if err != nil {
		return nil, err
	}
	pending := maps.Clone(values)
	if err := doc.editExisting(pending, origins); err != nil {
		return nil, err
	}
	lineEnd := documentLineEnd(data)
	for _, key := range keys {
		if value, add := pending[key]; add {
			n := len(doc.entries)
			if n > 0 && !strings.HasSuffix(doc.entries[n-1].Text, "\n") {
				doc.entries[n-1].Text += lineEnd
			}
			// editExisting removed every kept key from pending. A pending
			// key is new, and validateFormat already validated the whole map.
			var text strings.Builder
			writeAssignment(&text, key, value, lineEnd)
			doc.entries = append(doc.entries, entry{Key: key, Value: value, Text: text.String()})
			delete(pending, key)
		}
	}
	if len(pending) > 0 {
		return nil, fmt.Errorf("%w: missing variable order", ErrInvalid)
	}
	result := encodeLike(data, doc.Bytes())
	actual, err := Parse(result)
	if err != nil || !maps.Equal(actual, values) {
		return nil, fmt.Errorf("%w: edited document does not round trip", ErrInvalid)
	}
	return result, nil
}

func documentLineEnd(data []byte) string {
	if text, err := Text(data); err == nil {
		if line, _, found := bytes.Cut(text, []byte("\n")); found && bytes.HasSuffix(line, []byte("\r")) {
			return "\r\n"
		}
	}
	return "\n"
}

func (d *Document) editExisting(pending, origins map[string]string) error {
	targets := make(map[string]string, len(origins))
	for target, origin := range origins {
		if _, ok := pending[target]; !ok || targets[origin] != "" || origin == "" {
			return ErrInvalid
		}
		targets[origin] = target
	}
	kept := d.entries[:0]
	for _, e := range d.entries {
		if e.Key == "" {
			kept = append(kept, e)
			continue
		}
		key := e.Key
		if origins != nil {
			key = targets[e.Key]
			delete(targets, e.Key)
		}
		if value, keep := pending[key]; keep {
			kept = append(kept, e.edit(key, value))
			delete(pending, key)
		}
	}
	d.entries = kept
	if len(targets) > 0 {
		return ErrInvalid
	}
	return nil
}

func (e entry) edit(key, value string) entry {
	text := e.Text
	if key != e.Key {
		start := strings.LastIndex(text[:strings.IndexByte(text, '=')], e.Key)
		text = text[:start] + key + text[start+len(e.Key):]
	}
	if value != e.Value {
		text = changedAssignment(text, value)
	}
	return entry{Key: key, Value: value, Text: text}
}

// changedAssignment keeps the already-parsed key, export, spacing, comment and
// line ending. A value that no longer fits in its old quotes uses the canonical
// double-quoted representation.
func changedAssignment(text, value string) string {
	equals := strings.IndexByte(text, '=')
	prefix := text[:equals+1]
	rest := strings.TrimLeft(text[equals+1:], " \t")
	prefix += text[equals+1 : len(text)-len(rest)]
	rendered := "\"" + escaper.Replace(value) + "\""
	if rest != "" && (rest[0] == '\'' || rest[0] == '"') {
		_, suffix, _ := parseQuoted(rest)
		if rest[0] == '\'' && !strings.ContainsRune(value, '\'') {
			rendered = "'" + value + "'"
		}
		return prefix + rendered + suffix
	}
	line, ending, hasNewline := strings.Cut(rest, "\n")
	uncommented := line[:commentOffset(line)]
	suffix := line[len(strings.TrimRight(uncommented, " \t\r")):]
	if strings.HasPrefix(suffix, "#") {
		suffix = " " + suffix
	}
	if hasNewline {
		suffix += "\n" + ending
	}
	if value == unquotedValue(value) && !strings.ContainsAny(value, "\r\n") &&
		!strings.HasPrefix(value, "\"") && !strings.HasPrefix(value, "'") {
		rendered = value
	}
	return prefix + rendered + suffix
}

func encodeLike(original, text []byte) []byte {
	var order binary.AppendByteOrder
	switch {
	case bytes.HasPrefix(original, []byte{0xff, 0xfe}):
		order = binary.LittleEndian
	case bytes.HasPrefix(original, []byte{0xfe, 0xff}):
		order = binary.BigEndian
	default:
		bom := []byte{0xef, 0xbb, 0xbf}
		if bytes.HasPrefix(original, bom) && !bytes.HasPrefix(text, bom) {
			return append(bom, text...)
		}
		return text
	}
	// Count the UTF-16 units, then encode directly into the final byte order.
	// The former rune and uint16 slices duplicated the complete document.
	size := 2
	source := string(text)
	for _, r := range source {
		size += 2
		if r > 0xffff {
			size += 2
		}
	}
	encoded := make([]byte, 2, size)
	copy(encoded, original[:2])
	var units [2]uint16
	for _, r := range source {
		for _, unit := range utf16.AppendRune(units[:0], r) {
			encoded = order.AppendUint16(encoded, unit)
		}
	}
	return encoded
}
