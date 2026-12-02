package app

import (
	"context"
	"encoding/base64"
	"errors"
	"maps"
	"os"
	"slices"

	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/dotenv"
	"github.com/enbu-net/enbu/pkg/merge"
	"github.com/opencontainers/go-digest"
)

// VariablesResult is what a change of variables did here besides the
// environment.
type VariablesResult struct {
	Path string `json:"path"`
	// Local says whether the copy here now holds the environment's file: it
	// is updated only while it holds what enbu last wrote, so a change made
	// here is never lost, and a path this device never saved is not created.
	Local bool `json:"local"`
	// Warnings are what went wrong here without failing the change.
	Warnings []Warning `json:"warnings"`
}

// changeVariables is changeEnvironment for the variables of the key-value
// file at path (the environment's .env file when empty), and then brings the
// copy here up to date (updateLocalCopy).
func (a *App) changeVariables(ctx context.Context, target EnvironmentTarget, path string, op Operation, edit func(*dotenv.Document) error) (*VariablesResult, error) {
	s, resolved, reopen, err := a.openTarget(ctx, target)
	if err != nil {
		return nil, err
	}
	if path, err = variablePath(path, resolved); err != nil {
		s.Close()
		return nil, err
	}
	workspace, resource := s.workspace, s.resource(resolved.Name)
	var final string
	heads, err := a.changeResource(ctx, s, reopen, writeRequest{resource: resource, op: op, change: func(content envContent) error {
		err := content.editVariables(path, edit)
		final = content[fileKey(path)]
		return err
	}})
	if err != nil {
		return nil, err
	}
	result := &VariablesResult{Path: path, Warnings: []Warning{}}
	err = a.updateLocalState(ctx, workspace, func(local *config.LocalConfig) error {
		return a.withFolder(func(root *os.Root) error {
			result.Local, result.Warnings = updateLocalCopy(root, localFiles(local, resource), path, final, heads)
			return nil
		})
	})
	return result, err
}

// updateLocalCopy writes encoded, the environment's file at path now (empty
// when it left the environment), over the copy here, and records it, when
// the copy holds what enbu last wrote there. It reports whether the copy now
// holds the environment's file.
func updateLocalCopy(root *os.Root, record map[string]config.FileRecord, path, encoded string, heads []digest.Digest) (bool, []Warning) {
	rec, known := record[path]
	if !known || !regularFile(root, path) {
		return false, []Warning{}
	}
	if encoded == "" {
		removed, err := removeWritten(root, path, rec.Digest)
		if err != nil {
			return false, []Warning{pathWarning(WarningRemove, "remove", path, err)}
		}
		if removed {
			delete(record, path)
		}
		return removed, []Warning{}
	}
	data, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return false, []Warning{}
	}
	if _, err := writeFile(root, path, data, rec.Digest, false); err != nil {
		if errors.Is(err, errFileInTheWay) {
			return false, []Warning{}
		}
		return false, []Warning{pathWarning(WarningWriteBack, "write", path, err)}
	}
	record[path] = config.FileRecord{Digest: fileDigest(data), Base: digestStrings(heads)}
	return true, []Warning{}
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
