package app

import (
	"context"
	"encoding/base64"
	"maps"
	"slices"

	"github.com/enbu-net/enbu/pkg/dotenv"
	"github.com/enbu-net/enbu/pkg/merge"
)

// An environment holds files only. Its variables are the lines of one of
// them, the environment's .env file (ResolvedEnvironment.Output: .env for
// default, .env.NAME otherwise), a file like any other: the variable
// operations below edit its lines in place, keeping its comments and order,
// and a pull writes it with the rest.

// changeVariables is changeEnvironment for the variables of target.
func (a *App) changeVariables(ctx context.Context, target EnvironmentTarget, op Operation, edit func(vars map[string]string, doc *dotenv.Document) error) error {
	s, resolved, reopen, err := a.openTarget(ctx, target)
	if err != nil {
		return err
	}
	path := resolved.Output
	_, err = a.changeResource(ctx, s, reopen, writeRequest{resource: s.resource(resolved.Name), op: op, change: func(content envContent) error {
		return content.editVariables(path, func(doc *dotenv.Document) error { return edit(doc.Values(), doc) })
	}})
	return err
}

// Concurrent changes merge variable by variable, as they did when variables
// were stored one per key: before heads are merged, the variables of each
// one's .env file are laid out beside it as keys of their own (explode), and
// after the merge the file is written again from the merged variables
// (implode). So two people changing different variables never conflict, and
// two changing one variable differently see that variable as the conflict,
// by its name, to settle like before. The file keeps the comments and order
// the line by line merge of its text gives.

// layoutKey holds, while heads merge, the text of the environment's .env
// file under a name no file can have, so a rename (which moves the file to
// the new name's path) merges with an edit of the file like any other change.
var layoutKey = fileKey("")

// explode lays the variables of m's .env file out as keys, and moves the file
// itself to layoutKey. A file that is not a .env enbu can read stays a file.
func explode(m map[string]string) map[string]string {
	output := envContent(m).output()
	doc, err := envContent(m).document(output)
	if err != nil {
		return m
	}
	out := maps.Clone(m)
	if v, ok := out[fileKey(output)]; ok {
		out[layoutKey] = v
		delete(out, fileKey(output))
	}
	maps.Copy(out, doc.Values())
	return out
}

// explodeChoices is choices with a choice made on an environment's .env file
// also made on layoutKey, where its heads merge it.
func explodeChoices(choices map[string]merge.Choice, heads []map[string]string) map[string]merge.Choice {
	out := maps.Clone(choices)
	for _, h := range heads {
		if c, ok := choices[fileKey(envContent(h).output())]; ok {
			if out == nil {
				out = map[string]merge.Choice{}
			}
			out[layoutKey] = c
		}
	}
	return out
}

// isVariableKey reports whether key is an exploded variable.
func isVariableKey(key string) bool { return !isMetaKey(key) }

// fileLayout is the layout of text, the merged .env file named output, or nil
// when it is not a .env.
func fileLayout(text, output string, heads []map[string]string) *dotenv.Document {
	doc, err := envContent{fileKey(output): text}.document(output)
	if err != nil {
		// Heads that added one variable in different places merge, line by
		// line, into a file naming it twice: lay the variables out as a head
		// that reads did instead.
		return readableLayout(heads)
	}
	return doc
}

// implode writes merged's exploded variables back into its .env file. heads
// are the exploded contents that were merged. A conflict on the file itself
// is dropped when the heads' files differ only in their variables, which the
// variable conflicts (or merged values) settle; when they also differ in
// comments or blank lines, a person decides on the file, which the conflict
// names by its path.
func implode(merged map[string]string, conflicts []merge.Conflict, heads []map[string]string) (map[string]string, []merge.Conflict) {
	output := envContent(merged).output()
	key := fileKey(output)
	vars := map[string]string{}
	for k, v := range merged {
		if isVariableKey(k) {
			vars[k] = v
			delete(merged, k)
		}
	}
	text, hadLayout := merged[layoutKey]
	delete(merged, layoutKey)
	var layout *dotenv.Document
	kept := conflicts[:0]
	for _, c := range conflicts {
		if c.Key != layoutKey {
			kept = append(kept, c)
			continue
		}
		if l, ok := commonLayout(heads); ok {
			layout = l
			continue
		}
		c.Key = key
		kept = append(kept, c)
	}
	conflicts = kept
	if layout == nil && hadLayout {
		if layout = fileLayout(text, output, heads); layout == nil {
			// Not a .env: no variables came from it.
			merged[key] = text
			return merged, conflicts
		}
	}
	if layout == nil {
		layout = &dotenv.Document{}
	}
	for _, k := range layout.Keys() {
		if _, ok := vars[k]; !ok {
			layout.Unset(k)
		}
	}
	for _, k := range slices.Sorted(maps.Keys(vars)) {
		if err := layout.Set(k, vars[k]); err != nil {
			// A value Format refuses stays a key, as stored.
			merged[k] = vars[k]
		}
	}
	if data := layout.Bytes(); len(data) > 0 {
		merged[key] = base64.StdEncoding.EncodeToString(data)
	} else {
		delete(merged, key)
	}
	return merged, conflicts
}

// readableLayout is the .env file of the first head that has one enbu can
// read, or nil.
func readableLayout(heads []map[string]string) *dotenv.Document {
	for _, h := range heads {
		if _, ok := h[layoutKey]; !ok {
			continue
		}
		if doc, err := envContent(h).document(""); err == nil {
			return doc
		}
	}
	return nil
}

// commonLayout is the .env file of the first head that has one, if every
// head that has one agrees with it on everything but the variables.
func commonLayout(heads []map[string]string) (*dotenv.Document, bool) {
	var first *dotenv.Document
	for _, h := range heads {
		if _, ok := h[layoutKey]; !ok {
			continue
		}
		doc, err := envContent(h).document("")
		if err != nil {
			return nil, false
		}
		if first == nil {
			first = doc
			continue
		}
		if !slices.Equal(doc.Other(), first.Other()) {
			return nil, false
		}
	}
	return first, first != nil
}
