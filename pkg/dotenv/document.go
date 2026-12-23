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
		// An assignment spans its line, and the following lines a quoted
		// value goes on to.
		n := assignmentLength(rest)
		one, err := Parse([]byte(rest[:n]))
		if err != nil || len(one) != 1 {
			return nil, fmt.Errorf("%w: unexpected assignment", ErrInvalid)
		}
		for k, v := range one {
			doc.entries = append(doc.entries, entry{Key: k, Value: v, Text: rest[:n]})
		}
		rest = rest[n:]
		otherStart = len(source) - len(rest)
	}
	flushOther(len(source))
	return doc, nil
}

// assignmentLength is how many bytes of rest, which starts with an
// assignment Parse accepts, the assignment spans, through its newline.
func assignmentLength(rest string) int {
	equals := strings.IndexByte(rest, '=')
	after := strings.TrimLeft(rest[equals+1:], " \t")
	end := len(rest) - len(after)
	if after != "" && (after[0] == '\'' || after[0] == '"') {
		if _, tail, err := parseQuoted(after); err == nil {
			end = len(rest) - len(tail)
		}
	}
	if i := strings.IndexByte(rest[end:], '\n'); i >= 0 {
		return end + i + 1
	}
	return len(rest)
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

// text is the text of the assignment of key.
func (d *Document) text(key string) (string, bool) {
	for _, e := range d.entries {
		if e.Key == key {
			return e.Text, true
		}
	}
	return "", false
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
