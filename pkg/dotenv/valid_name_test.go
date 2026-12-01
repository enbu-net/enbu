package dotenv

import (
	"regexp"
	"testing"

	"pgregory.net/rapid"
)

// The pattern ValidName implements, kept here as its specification.
var namePattern = regexp.MustCompile(`^[\p{L}_][\p{L}\p{N}\p{M}_]*$`)

func TestValidNameMatchesItsPattern(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"", "_", "A", "a1", "1a", "é", "é", "́e", "A-B", "名前", "x\xff", "�", "Ⅻ", "x٣"} {
		if got, want := ValidName(name), namePattern.MatchString(name); got != want {
			t.Errorf("ValidName(%q) = %v, want %v", name, got, want)
		}
	}
	rapid.Check(t, func(t *rapid.T) {
		name := rapid.OneOf(rapid.String(), rapid.StringMatching(`[\p{L}_][\p{L}\p{N}\p{M}_\-.]{0,8}`)).Draw(t, "name")
		if got, want := ValidName(name), len(name) <= MaxKeyBytes && namePattern.MatchString(name); got != want {
			t.Fatalf("ValidName(%q) = %v, want %v", name, got, want)
		}
	})
}
