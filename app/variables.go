package app

import (
	"context"
	"encoding/base64"
	"fmt"
	"maps"
	"slices"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/dotenv"
	"github.com/enbu-net/enbu/pkg/merge"
)

// An environment holds files only. Its variables are the lines of one of
// them, the environment's .env file (ResolvedEnvironment.Output: .env for
// default, .env.NAME otherwise), a file like any other: the variable
// operations below edit its lines in place, keeping its comments and order,
// and a pull writes it with the rest.

// variablesOf reads the variables of the .env file at path in an
// environment's content: none when it has no such file.
func variablesOf(secrets map[string]string, path string) (map[string]string, error) {
	doc, err := variablesDocument(secrets, path)
	if err != nil {
		return nil, err
	}
	return doc.Values(), nil
}

func variablesDocument(secrets map[string]string, path string) (*dotenv.Document, error) {
	encoded, ok := secrets[fileKey(path)]
	if !ok {
		return &dotenv.Document{}, nil
	}
	data, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, fmt.Errorf("decoding file %q: %w", path, err)
	}
	doc, err := dotenv.ParseDocument(data)
	if err != nil {
		return nil, apperr.Wrap(apperr.CodeOutputUnreadable,
			fmt.Sprintf("%s in the environment is not a .env file enbu can read", path), err, apperr.Params{"file": path})
	}
	return doc, nil
}

// editVariables changes the .env file at path in secrets with edit. A file
// left with nothing in it leaves the environment.
func editVariables(secrets map[string]string, path string, edit func(*dotenv.Document) error) error {
	doc, err := variablesDocument(secrets, path)
	if err != nil {
		return err
	}
	if err := edit(doc); err != nil {
		return err
	}
	data := doc.Bytes()
	if len(data) == 0 {
		delete(secrets, fileKey(path))
		return nil
	}
	if len(data) > MaxFileBytes {
		return fileTooLarge(path)
	}
	secrets[fileKey(path)] = base64.StdEncoding.EncodeToString(data)
	return checkFiles(secrets, path)
}

// changeVariables is changeSecretAt for the variables of env.
func (a *App) changeVariables(ctx context.Context, env string, expected *EnvironmentTarget, op writeOp, edit func(vars map[string]string, doc *dotenv.Document) error) error {
	s, resolved, reopen, err := a.openTarget(ctx, env, expected)
	if err != nil {
		return err
	}
	path := resolved.Output
	return a.changeResource(ctx, s, reopen, s.resource(resolved.Name), op, nil, nil, nil, func(secrets map[string]string) error {
		return editVariables(secrets, path, func(doc *dotenv.Document) error { return edit(doc.Values(), doc) })
	})
}

// Concurrent changes merge variable by variable, as they did when variables
// were stored one per key: before heads are merged, the variables of each
// one's .env file are laid out beside it as keys of their own (explode), and
// after the merge the file is written again from the merged variables
// (implode). So two people changing different variables never conflict, and
// two changing one variable differently see that variable as the conflict,
// by its name, to settle like before. The file keeps the comments and order
// the line by line merge of its text gives.

// envOutput is the .env file of the environment content m belongs to.
func envOutput(m map[string]string) string {
	name := m[metaName]
	if name == "" {
		name = config.DefaultEnvironment
	}
	return config.DefaultOutput(name)
}

// layoutKey holds, while heads merge, the text of the environment's .env
// file under a name no file can have, so a rename (which moves the file to
// the new name's path) merges with an edit of the file like any other change.
var layoutKey = fileKey("")

// explode lays the variables of m's .env file out as keys, and moves the file
// itself to layoutKey. A file that is not a .env enbu can read stays a file.
func explode(m map[string]string) map[string]string {
	output := envOutput(m)
	doc, err := variablesDocument(m, output)
	if err != nil {
		return m
	}
	out := maps.Clone(m)
	if v, ok := out[fileKey(output)]; ok {
		out[layoutKey] = v
		delete(out, fileKey(output))
	}
	for k, v := range doc.Values() {
		out[k] = v
	}
	return out
}

// explodeChoices is choices with a choice made on an environment's .env file
// also made on layoutKey, where its heads merge it.
func explodeChoices(choices map[string]merge.Choice, heads []map[string]string) map[string]merge.Choice {
	out := maps.Clone(choices)
	for _, h := range heads {
		if c, ok := choices[fileKey(envOutput(h))]; ok {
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

// implode writes merged's exploded variables back into its .env file. heads
// are the exploded contents that were merged. A conflict on the file itself
// is dropped when the heads' files differ only in their variables, which the
// variable conflicts (or merged values) settle; when they also differ in
// comments or blank lines, a person decides on the file, which the conflict
// names by its path.
func implode(merged map[string]string, conflicts []merge.Conflict, heads []map[string]string) (map[string]string, []merge.Conflict) {
	output := envOutput(merged)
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
	if layout == nil {
		layout = &dotenv.Document{}
		if hadLayout {
			doc, err := variablesDocument(map[string]string{key: text}, output)
			if err != nil {
				// Heads that added one variable in different places merge,
				// line by line, into a file naming it twice: lay the
				// variables out as a head that reads did instead.
				doc = readableLayout(heads)
			}
			if doc == nil {
				// Not a .env: no variables came from it.
				merged[key] = text
				return merged, conflicts
			}
			layout = doc
		}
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
		if doc, err := variablesDocument(h, ""); err == nil {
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
		doc, err := variablesDocument(h, "")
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
