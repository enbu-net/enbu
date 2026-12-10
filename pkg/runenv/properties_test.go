package runenv

import (
	"bytes"
	"strings"
	"testing"

	"pgregory.net/rapid"
)

// secretText draws text over letters no part of Concealed uses, so a value
// can only appear in the output where the command wrote it.
var secretText = rapid.StringMatching(`[xyz019]{0,12}`)

func masked(t *rapid.T, values [][]byte, chunks []string) string {
	var out bytes.Buffer
	m := NewMasker(&out, values)
	for _, c := range chunks {
		if n, err := m.Write([]byte(c)); err != nil || n != len(c) {
			t.Fatalf("Write(%q) = %d, %v", c, n, err)
		}
	}
	if err := m.Flush(); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

// However the command's output is cut into writes, the masked output is the
// same, and no value long enough to mask is left in it.
func TestPropertyMaskerHidesEveryValueWhateverTheWrites(t *testing.T) {
	t.Parallel()
	rapid.Check(t, func(t *rapid.T) {
		secrets := rapid.MapOf(rapid.StringMatching(`[A-Z]{1,3}`), secretText).Draw(t, "secrets")
		values := MaskedValues(secrets)
		var text strings.Builder
		for _, part := range rapid.SliceOf(rapid.OneOf(secretText, rapid.SampledFrom(mapValues(secrets)))).Draw(t, "parts") {
			text.WriteString(part)
		}
		whole := text.String()
		var chunks []string
		for rest := whole; rest != ""; {
			n := rapid.IntRange(1, len(rest)).Draw(t, "chunk")
			chunks, rest = append(chunks, rest[:n]), rest[n:]
		}
		once, cut := masked(t, values, []string{whole}), masked(t, values, chunks)
		if once != cut {
			t.Fatalf("written at once %q, in pieces %q", once, cut)
		}
		for _, v := range values {
			if bytes.Contains([]byte(cut), v) {
				t.Fatalf("%q is in the output %q", v, cut)
			}
		}
	})
}

func mapValues(m map[string]string) []string {
	out := []string{"xyz019"}
	for _, v := range m {
		out = append(out, v)
	}
	return out
}

// A loader variable passes only when --allow names it, whatever this device
// let pass before.
func TestPropertyLoaderVariablesPassOnlyWhenAllowed(t *testing.T) {
	t.Parallel()
	names := []string{"PATH", "LD_PRELOAD", "NODE_OPTIONS", "DB_URL", "TOKEN", "path"}
	rapid.Check(t, func(t *rapid.T) {
		all := map[string]string{}
		for _, n := range rapid.SliceOfDistinct(rapid.SampledFrom(names), rapid.ID).Draw(t, "all") {
			all[n] = "v"
		}
		allowed, known := map[string]bool{}, map[string]bool{}
		for _, n := range rapid.SliceOf(rapid.SampledFrom(names)).Draw(t, "allowed") {
			allowed[strings.ToUpper(n)] = true
		}
		for _, n := range rapid.SliceOf(rapid.SampledFrom(names)).Draw(t, "known") {
			known[strings.ToUpper(n)] = true
		}
		for name := range Passed(all, allowed, known) {
			upper := strings.ToUpper(name)
			if !allowed[upper] && (IsLoaderVariable(name) || !known[upper]) {
				t.Fatalf("%s passed: allowed %v, known %v", name, allowed, known)
			}
		}
	})
}
