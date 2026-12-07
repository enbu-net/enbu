package app

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strconv"
	"strings"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/dotenv"
)

// envContent is what one revision of an environment holds, the plaintext of
// every revision: its files, each under the reserved key enbu:file:PATH with
// the file's bytes in standard base64, and the environment's own name and
// deletion under keys of their own. No dotenv variable can have such a key (a
// variable name has no ':'), so only members can read the list of
// environments, any member can create or rename one, and a file is encrypted,
// signed, merged and kept in history like any key: two people changing one
// file differently is a conflict a person settles, and a change to another
// file, or a rename made at the same time, merges.
//
// While heads merge, the variables of the environment's .env file are laid
// out beside it as keys of their own (explode, implode), so a merge works on
// plain string maps; envContent is the form a revision is stored and read in.
type envContent map[string]string

const (
	metaPrefix = "enbu:"
	metaName   = metaPrefix + "name"
	// metaDeleted marks an environment deleted without purging its revisions.
	metaDeleted = metaPrefix + "deleted"
	filePrefix  = metaPrefix + "file:"
)

// FileKeyPrefix starts the key of a file in an environment's content, as a
// conflict names it.
const FileKeyPrefix = filePrefix

func isMetaKey(key string) bool { return strings.HasPrefix(key, metaPrefix) }

func isFileKey(key string) bool { return strings.HasPrefix(key, filePrefix) }

func fileKey(path string) string { return filePrefix + path }

// isEnvMetaKey reports whether key describes the environment itself (its
// name, its deletion) rather than its content: its files, and their
// variables while heads merge.
func isEnvMetaKey(key string) bool {
	return isMetaKey(key) && !isFileKey(key) && !strings.HasPrefix(key, varPrefix)
}

// decodeContent reads the plaintext of a revision: a bounded JSON object of strings.
func decodeContent(data []byte) (envContent, error) {
	c, _, err := decodeContentMeasured(data)
	return c, err
}

func decodeContentMeasured(data []byte) (envContent, contentMeasure, error) {
	measure, err := measureContent(data)
	if err != nil {
		return nil, contentMeasure{}, err
	}
	c, err := unmarshalContent(data)
	return c, measure, err
}

func unmarshalContent(data []byte) (envContent, error) {
	var c envContent
	if err := json.Unmarshal(data, &c); err != nil {
		return nil, fmt.Errorf("parsing environment content: %w", err)
	}
	if c == nil {
		return nil, errors.New("parsing environment content: expected a JSON object")
	}
	return c, nil
}

// encode is the plaintext of a revision holding c.
func (c envContent) encode() []byte {
	if c == nil {
		c = envContent{}
	}
	data, _ := json.Marshal(c) //nolint:errchkjson // a map of strings always encodes
	return data
}

// name is the environment's name, or "" when it names none.
func (c envContent) name() string { return c[metaName] }

func (c envContent) deleted() bool { return c[metaDeleted] != "" }

func (c envContent) rename(name string) { c[metaName] = name }

func (c envContent) markDeleted(name string) {
	c[metaName] = name
	c[metaDeleted] = "1"
}

// output is the environment's .env file.
func (c envContent) output() string {
	name := c.name()
	if name == "" {
		name = config.DefaultEnvironment
	}
	return config.DefaultOutput(name)
}

// visible is what a person sees of plain keys: no reserved key at all.
func (c envContent) visible() envContent {
	return c.without(isMetaKey)
}

// body is the environment's content without its name and deletion: its
// files.
func (c envContent) body() envContent {
	return c.without(isEnvMetaKey)
}

func (c envContent) without(drop func(string) bool) envContent {
	if c == nil {
		return nil
	}
	out := make(envContent, len(c))
	for k, v := range c {
		if !drop(k) {
			out[k] = v
		}
	}
	return out
}

// files decodes the environment's files, by path, refusing any a member
// wrote that enbu would not add.
func (c envContent) files() (map[string][]byte, error) {
	out := map[string][]byte{}
	var total int
	for k, v := range c {
		path, ok := strings.CutPrefix(k, filePrefix)
		if !ok {
			continue
		}
		// A member may write anything: a path enbu would refuse to add is
		// refused here too, before anything is written, and so is one that
		// is not in the form enbu stores (two keys for one file).
		clean, err := cleanFilePath(path)
		if err != nil {
			return nil, err
		}
		if clean != path {
			return nil, apperr.New(apperr.CodeFilePathInvalid, fmt.Sprintf("file path %s: not in NFC", strconv.QuoteToASCII(path)), apperr.Params{paramPath: clean})
		}
		if base64.StdEncoding.DecodedLen(len(v)) > MaxFileBytes+3 {
			return nil, fileTooLarge(path)
		}
		data, err := base64.StdEncoding.DecodeString(v)
		if err != nil {
			return nil, fmt.Errorf("decoding file %q: %w", path, err)
		}
		if len(data) > MaxFileBytes {
			return nil, fileTooLarge(path)
		}
		total += len(data)
		if len(out) >= MaxFiles || total > MaxFilesBytes {
			return nil, fileTooLarge(path)
		}
		out[path] = data
	}
	return out, nil
}

// checkFiles refuses content whose files exceed what an environment holds.
func (c envContent) checkFiles(changed string) error {
	var count, total int
	for k, v := range c {
		if !isFileKey(k) {
			continue
		}
		count++
		total += base64.StdEncoding.DecodedLen(len(v)) - strings.Count(v[max(len(v)-2, 0):], "=")
	}
	if count > MaxFiles || total > MaxFilesBytes {
		return fileTooLarge(changed)
	}
	return nil
}

// variables reads the variables of the .env file at path: none when the
// environment has no such file.
func (c envContent) variables(path string) (map[string]string, error) {
	doc, err := c.document(path)
	if err != nil {
		return nil, err
	}
	return doc.Values(), nil
}

// document parses the .env file at path, or is empty without one.
func (c envContent) document(path string) (*dotenv.Document, error) {
	encoded, ok := c[fileKey(path)]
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
			path+" in the environment is not a .env file enbu can read", err, apperr.Params{"file": path})
	}
	return doc, nil
}

// editVariables changes the .env file at path with edit. A file left with
// nothing in it leaves the environment.
func (c envContent) editVariables(path string, edit func(*dotenv.Document) error) error {
	doc, err := c.document(path)
	if err != nil {
		return err
	}
	if err := edit(doc); err != nil {
		return err
	}
	data := doc.Bytes()
	if len(data) == 0 {
		delete(c, fileKey(path))
		return nil
	}
	if len(data) > MaxFileBytes {
		return fileTooLarge(path)
	}
	c[fileKey(path)] = base64.StdEncoding.EncodeToString(data)
	return c.checkFiles(path)
}

// display is content as a history diff shows it: the variables of the
// environment's .env file (output) by name, and its other files as
// "file:PATH" (no variable name has a ':'). The .env file itself shows
// through its variables, unless it is not a .env enbu can read.
func (c envContent) display(output string) map[string]string {
	out := map[string]string{}
	rest := c
	if doc, err := c.document(output); err == nil {
		maps.Copy(out, doc.Values())
		rest = maps.Clone(c)
		delete(rest, fileKey(output))
	}
	for k, v := range rest {
		out[displayKey(k)] = v
	}
	return out
}
