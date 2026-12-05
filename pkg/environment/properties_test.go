package environment

import (
	"encoding/base64"
	"maps"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/merge"
	"pgregory.net/rapid"
)

var (
	propPaths = []string{".env", ".env.prod", "config/app.env", "certs/server.pem", "notes.txt"}
	propNames = []string{"HOST", "PORT", "TOKEN", "A_B"}
	propValue = rapid.StringMatching(`[a-z0-9 #=]{0,6}`)
)

// keyValueText draws the text of a key-value file: variables, comments and
// blank lines.
func keyValueText(t *rapid.T, label string) string {
	var b strings.Builder
	for _, line := range rapid.SliceOfN(rapid.IntRange(0, 2), 0, 5).Draw(t, label) {
		switch line {
		case 0:
			b.WriteString(rapid.SampledFrom(propNames).Draw(t, label+"-name") + "=" + rapid.StringMatching(`[a-z0-9]{0,6}`).Draw(t, label+"-value") + "\n")
		case 1:
			b.WriteString("# " + rapid.StringMatching(`[a-z]{0,6}`).Draw(t, label+"-comment") + "\n")
		default:
			b.WriteString("\n")
		}
	}
	return b.String()
}

// content draws what a revision may hold: a name, key-value files and other
// files.
func content(t *rapid.T) Content {
	c := Content{}
	if rapid.Bool().Draw(t, "named") {
		c.Rename(rapid.SampledFrom([]string{"default", "prod", "staging"}).Draw(t, "name"))
	}
	for _, path := range rapid.SliceOfDistinct(rapid.SampledFrom(propPaths), rapid.ID).Draw(t, "paths") {
		text := keyValueText(t, path)
		if path == "notes.txt" || path == "certs/server.pem" {
			text = propValue.Draw(t, path+"-text")
		}
		c[FileKey(path)] = base64.StdEncoding.EncodeToString([]byte(text))
	}
	return c
}

// A revision reads back as it was written.
func TestPropertyEncodeDecode(t *testing.T) {
	t.Parallel()
	rapid.Check(t, func(t *rapid.T) {
		c := content(t)
		got, err := Decode(c.Encode())
		if err != nil || !maps.Equal(got, c) {
			t.Fatalf("Decode(Encode(%v)) = %v, %v", c, got, err)
		}
	})
}

// Laying files out as variables and writing them back changes nothing, so a
// merge of one head is that head.
func TestPropertyExplodeImplode(t *testing.T) {
	t.Parallel()
	rapid.Check(t, func(t *rapid.T) {
		c := content(t)
		exploded := Explode(c)
		back, conflicts := Implode(maps.Clone(exploded), nil, []map[string]string{exploded})
		if len(conflicts) != 0 || !maps.Equal(back, c) {
			t.Fatalf("Implode(Explode(%v)) = %v, %v", c, back, conflicts)
		}
	})
}

// Two heads that agree merge into what they agree on, whatever the base,
// and a change on one side only is taken.
func TestPropertyMergeTakesOneSidedChanges(t *testing.T) {
	t.Parallel()
	rapid.Check(t, func(t *rapid.T) {
		base, changed := content(t), content(t)
		for _, heads := range [][]Content{{changed, changed}, {base, changed}, {changed, base}} {
			got, conflicts := mergeContents(base, heads...)
			if len(conflicts) != 0 || !maps.Equal(got, changed) {
				t.Fatalf("merge(%v, %v) = %v, %v", base, heads, got, conflicts)
			}
		}
	})
}

// Two people changing different variables of one key-value file never
// conflict, and both changes are kept.
func TestPropertyDifferentVariablesMerge(t *testing.T) {
	t.Parallel()
	rapid.Check(t, func(t *rapid.T) {
		path := rapid.SampledFrom([]string{".env", "config/app.env"}).Draw(t, "path")
		file := func(vars map[string]string) Content {
			var b strings.Builder
			for _, name := range propNames {
				b.WriteString(name + "=" + vars[name] + "\n")
			}
			return Content{FileKey(path): base64.StdEncoding.EncodeToString([]byte(b.String()))}
		}
		vars := map[string]string{}
		for _, name := range propNames {
			vars[name] = rapid.StringMatching(`[a-z0-9]{1,4}`).Draw(t, name)
		}
		i := rapid.IntRange(0, len(propNames)-1).Draw(t, "ours")
		j := rapid.IntRange(0, len(propNames)-1).Filter(func(j int) bool { return j != i }).Draw(t, "theirs")
		ours, theirs, want := maps.Clone(vars), maps.Clone(vars), maps.Clone(vars)
		ours[propNames[i]], want[propNames[i]] = "ours", "ours"
		theirs[propNames[j]], want[propNames[j]] = "theirs", "theirs"
		got, conflicts := mergeContents(file(vars), file(ours), file(theirs))
		if len(conflicts) != 0 {
			t.Fatalf("conflicts: %v", conflicts)
		}
		if read, err := got.Variables(path); err != nil || !maps.Equal(read, want) {
			t.Fatalf("variables = %v, %v, want %v", read, err, want)
		}
	})
}

func mergeContents(base Content, heads ...Content) (Content, []merge.Conflict) {
	exploded := make([]map[string]string, len(heads))
	for i, h := range heads {
		exploded[i] = Explode(h)
	}
	merged, conflicts := merge.MergeWith([]map[string]string{Explode(base)}, exploded, nil, MergeFile)
	merged, conflicts = Implode(merged, conflicts, exploded)
	return Content(merged), conflicts
}
