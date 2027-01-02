package next

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

const maxNameBytes = 512

// NameProblem says why a shared name, environment or device label is refused.
type NameProblem string

const (
	NameEmpty     NameProblem = "empty"
	NameTooLong   NameProblem = "too_long"
	NameEncoding  NameProblem = "encoding"
	NameReserved  NameProblem = "reserved"
	NameSpace     NameProblem = "space"
	NameSeparator NameProblem = "separator"
	NameHidden    NameProblem = "hidden"
	NameForm      NameProblem = "form"
)

// NameError identifies the refused name for the person who chose it.
type NameError struct {
	Name    string
	Problem NameProblem
}

func (e *NameError) Error() string { return "invalid shared name: " + string(e.Problem) }
func (e *NameError) Unwrap() error { return ErrInvalid }

// NormalizeName is for names entering the system: a file picker, a command
// line, a text field. macOS often returns decomposed names that look exactly
// like the composed spelling. A decoder never normalizes, it refuses.
func NormalizeName(name string) string { return norm.NFC.String(name) }

// ValidFileName reports whether a hierarchical name can be shared.
// Hierarchy is part of the authenticated logical name. It is never a local path.
func ValidFileName(name string) bool { return validFile(name) }

func validFile(name string) bool { return CheckFileName(name) == nil }
func validName(s string) bool    { return nameProblem(s) == "" }

// CheckFileName returns a *NameError for a name that cannot be shared.
func CheckFileName(name string) error {
	problem := NameProblem("")
	switch {
	case len(name) > maxNameBytes:
		problem = NameTooLong
	case strings.Contains(name, ":"):
		problem = NameSeparator
	default:
		for part := range strings.SplitSeq(name, "/") {
			if problem = nameProblem(part); problem != "" {
				break
			}
		}
	}
	if problem != "" {
		return &NameError{Name: name, Problem: problem}
	}
	return nil
}

func nameProblem(s string) NameProblem {
	switch {
	case s == "":
		return NameEmpty
	case len(s) > maxNameBytes:
		return NameTooLong
	case !utf8.ValidString(s):
		return NameEncoding
	case s == "." || s == "..":
		return NameReserved
	case strings.TrimSpace(s) != s:
		return NameSpace
	case strings.ContainsAny(s, "/\\"):
		return NameSeparator
	case hasHidden(s):
		return NameHidden
	case !norm.NFC.IsNormalString(s):
		return NameForm
	}
	return ""
}

// HiddenRune reports characters that are invisible, break a line or change
// the direction of the text around them, so two names could look the same.
func HiddenRune(r rune) bool {
	if r < 0x7f {
		return r < 0x20
	}
	return unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp,
		unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector) || r == '\u2800'
}

const (
	joiner       = '\u200d'
	emojiStyle   = '\ufe0f'
	enclosingKey = '\u20e3'
)

// An emoji sequence needs two otherwise hidden characters: the emoji style
// selector and the joiner. Accept them only in the positions where they are
// part of such a sequence, never next to letters, marks or each other.
func hasHidden(s string) bool {
	// Snapshots validate every row, and most names need no closer look.
	if !strings.ContainsFunc(s, HiddenRune) {
		return false
	}
	runes := []rune(s)
	for i, r := range runes {
		if !HiddenRune(r) {
			continue
		}
		var before, after rune
		if i > 0 {
			before = runes[i-1]
		}
		if i+1 < len(runes) {
			after = runes[i+1]
		}
		switch r {
		case emojiStyle:
			key := after == enclosingKey && (before >= '0' && before <= '9' || before == '#' || before == '*')
			if !emoji(before) && !key {
				return true
			}
		case joiner:
			if before == emojiStyle && i > 1 {
				before = runes[i-2]
			}
			if !emoji(before) || !emoji(after) {
				return true
			}
		default:
			return true
		}
	}
	return false
}

// emoji covers the blocks whose symbols take part in joined sequences,
// including skin tones. The standard library has no pictographic property.
func emoji(r rune) bool {
	switch {
	case r >= 0x1f000 && r <= 0x1faff, r >= 0x2600 && r <= 0x27bf, r >= 0x2b00 && r <= 0x2bff:
		return unicode.In(r, unicode.So, unicode.Sk)
	}
	return false
}
