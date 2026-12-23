package dotenv

import (
	"fmt"
	"strings"
)

// Document is a .env file kept as it was written, line for line, so a change
// to one variable leaves its comments, order and quoting alone.
type Document struct {
	entries []entry
}

// entry is one assignment, with the text it spans (one line, or several for a
// quoted multi-line value), or a run of text that is not one (comments and
// blank lines), with Key empty.
type entry struct {
	Key, Value string
	Text       string
}

// ParseDocument reads data as Parse does and keeps its layout.
func ParseDocument(data []byte) (*Document, error) {
	if _, err := Parse(data); err != nil {
		return nil, err
	}
	text, err := Text(data)
	if err != nil {
		return nil, err
	}
	source := string(text)
	rest := source
	doc := &Document{}
	otherStart := 0
	// Keep a contiguous comment/blank-line run as one slice of the decoded
	// text, rather than copying the entire run for every line.
	flushOther := func(end int) {
		if otherStart < end {
			doc.entries = append(doc.entries, entry{Text: source[otherStart:end]})
		}
	}
	for rest != "" {
		line, _, found := strings.Cut(rest, "\n")
		if found {
			line = rest[:len(line)+1]
		}
		trimmed := strings.TrimLeft(line, " \t\r\n\ufeff")
		if trimmed == "" || trimmed[0] == '#' {
			rest = rest[len(line):]
			continue
		}
		flushOther(len(source) - len(rest))
		// The full document was validated by Parse above. Use the same
		// assignment parser directly to find the end and value, without
		// re-encoding the assignment or allocating a one-entry map.
		assignment := rest
		if len(rest) == len(source) {
			assignment = strings.TrimPrefix(assignment, "\ufeff")
		}
		key, value, after, err := parseAssignment(strings.TrimLeft(assignment, " \t\r\n"))
		if err != nil {
			return nil, fmt.Errorf("%w: unexpected assignment", ErrInvalid)
		}
		doc.entries = append(doc.entries, entry{Key: key, Value: value, Text: rest[:len(rest)-len(after)]})
		rest = after
		otherStart = len(source) - len(rest)
	}
	flushOther(len(source))
	return doc, nil
}

func (d *Document) Values() map[string]string {
	out := map[string]string{}
	for _, e := range d.entries {
		if e.Key != "" {
			out[e.Key] = e.Value
		}
	}
	return out
}

// indexedEntries gives the assignment and its original text together, so a
// merge can resolve changed keys without repeatedly scanning the document.
func (d *Document) indexedEntries() map[string]entry {
	out := make(map[string]entry, len(d.entries))
	for _, e := range d.entries {
		if e.Key != "" {
			out[e.Key] = e
		}
	}
	return out
}

// Keys returns the variable names of d in the order they appear.
func (d *Document) Keys() []string {
	var out []string
	for _, e := range d.entries {
		if e.Key != "" {
			out = append(out, e.Key)
		}
	}
	return out
}

// Other returns the text of d that is not an assignment: its comments and
// blank lines, in order.
func (d *Document) Other() []string {
	var out []string
	for _, e := range d.entries {
		if e.Key == "" {
			out = append(out, e.Text)
		}
	}
	return out
}

// Set gives key the value value: in place when d has it, at the end when not.
func (d *Document) Set(key, value string) error {
	text, err := Format(map[string]string{key: value})
	if err != nil {
		return err
	}
	for i, e := range d.entries {
		if e.Key == key {
			if e.Value != value {
				d.entries[i] = entry{Key: key, Value: value, Text: string(text)}
			}
			return nil
		}
	}
	if n := len(d.entries); n > 0 && !strings.HasSuffix(d.entries[n-1].Text, "\n") {
		d.entries[n-1].Text += "\n"
	}
	d.entries = append(d.entries, entry{Key: key, Value: value, Text: string(text)})
	return nil
}

func (d *Document) Unset(key string) {
	for i, e := range d.entries {
		if e.Key == key {
			d.entries = append(d.entries[:i], d.entries[i+1:]...)
			return
		}
	}
}

func (d *Document) Bytes() []byte {
	var b strings.Builder
	for _, e := range d.entries {
		b.WriteString(e.Text)
	}
	return []byte(b.String())
}
