package environment

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strconv"
	"strings"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/dotenv"
)

// Content is what one revision of an environment holds, the plaintext of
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
// plain string maps; Content is the form a revision is stored and read in.
type Content map[string]string

const (
	errDecodeFile = "decoding file %q: %w"
	metaPrefix    = "enbu:"
	NameKey       = metaPrefix + "name"
	// DeletedKey marks an environment deleted without purging its revisions.
	DeletedKey = metaPrefix + "deleted"
	FilePrefix = metaPrefix + "file:"
)

func IsMetaKey(key string) bool { return strings.HasPrefix(key, metaPrefix) }

func IsFileKey(key string) bool { return strings.HasPrefix(key, FilePrefix) }

func FileKey(path string) string { return FilePrefix + path }

// IsEnvironmentKey reports whether key describes the environment itself (its
// name, its deletion) rather than its content: its files, and their
// variables while heads merge.
func IsEnvironmentKey(key string) bool {
	return IsMetaKey(key) && !IsFileKey(key) && !strings.HasPrefix(key, varPrefix)
}

// Decode reads the plaintext of a revision: a JSON object of strings.
func Decode(data []byte) (Content, error) {
	var c Content
	if err := json.Unmarshal(data, &c); err != nil {
		return nil, fmt.Errorf("parsing environment content: %w", err)
	}
	if c == nil {
		return nil, errors.New("parsing environment content: expected a JSON object")
	}
	if err := c.CheckFiles(""); err != nil {
		return nil, fmt.Errorf("parsing environment content: %w", err)
	}
	return c, nil
}

// Encode is the plaintext of a revision holding c.
func (c Content) Encode() []byte {
	if c == nil {
		c = Content{}
	}
	data, _ := json.Marshal(c) //nolint:errchkjson // a map of strings always encodes
	return data
}

// Name is the environment's name, or "" when it names none.
func (c Content) Name() string { return c[NameKey] }

func (c Content) Deleted() bool { return c[DeletedKey] != "" }

func (c Content) Rename(name string) { c[NameKey] = name }

func (c Content) MarkDeleted(name string) {
	c[NameKey] = name
	c[DeletedKey] = "1"
}

// Output is the environment's .env file.
func (c Content) Output() string {
	name := c.Name()
	if name == "" {
		name = DefaultName
	}
	return OutputFile(name)
}

// Visible is what a person sees of plain keys: no reserved key at all.
func (c Content) Visible() Content {
	return c.without(IsMetaKey)
}

// Body is the environment's content without its name and deletion: its
// files.
func (c Content) Body() Content {
	return c.without(IsEnvironmentKey)
}

func (c Content) without(drop func(string) bool) Content {
	if c == nil {
		return nil
	}
	out := make(Content, len(c))
	for k, v := range c {
		if !drop(k) {
			out[k] = v
		}
	}
	return out
}

// Files decodes the environment's files, by path, refusing any a member
// wrote that enbu would not add.
func (c Content) Files() (map[string][]byte, error) {
	out := map[string][]byte{}
	var total int
	for k, v := range c {
		path, ok := strings.CutPrefix(k, FilePrefix)
		if !ok {
			continue
		}
		// A member may write anything: a path enbu would refuse to add is
		// refused here too, before anything is written, and so is one that
		// is not in the form enbu stores (two keys for one file).
		clean, err := CleanPath(path)
		if err != nil {
			return nil, err
		}
		if clean != path {
			return nil, apperr.New(apperr.CodeFilePathInvalid, fmt.Sprintf("file path %s: not in NFC", strconv.QuoteToASCII(path)), apperr.Params{paramPath: clean})
		}
		// DecodeString allocates for the encoded length before it discovers
		// invalid base64. Bound that length as well as the decoded result.
		if len(v) > base64.StdEncoding.EncodedLen(MaxFileBytes) {
			return nil, FileTooLarge(path)
		}
		data, err := base64.StdEncoding.DecodeString(v)
		if err != nil {
			return nil, fmt.Errorf(errDecodeFile, path, err)
		}
		if len(data) > MaxFileBytes {
			return nil, FileTooLarge(path)
		}
		total += len(data)
		if len(out) >= MaxFiles || total > MaxFilesBytes {
			return nil, FileTooLarge(path)
		}
		out[path] = data
	}
	return out, nil
}

// CheckFiles refuses content whose files exceed what an environment holds.
func (c Content) CheckFiles(changed string) error {
	var count, total int
	for k, v := range c {
		if !IsFileKey(k) {
			continue
		}
		path := strings.TrimPrefix(k, FilePrefix)
		count++
		if changed == "" {
			changed = path
		}
		if count > MaxFiles || len(v) > base64.StdEncoding.EncodedLen(MaxFileBytes) {
			return FileTooLarge(changed)
		}
		data, err := base64.StdEncoding.DecodeString(v)
		if err != nil {
			return fmt.Errorf(errDecodeFile, path, err)
		}
		total += len(data)
		if len(data) > MaxFileBytes || total > MaxFilesBytes {
			return FileTooLarge(changed)
		}
	}
	return nil
}

// Variables reads the variables of the .env file at path: none when the
// environment has no such file.
func (c Content) Variables(path string) (map[string]string, error) {
	doc, err := c.Document(path)
	if err != nil {
		return nil, err
	}
	return doc.Values(), nil
}

// Document parses the .env file at path, or is empty without one.
func (c Content) Document(path string) (*dotenv.Document, error) {
	encoded, ok := c[FileKey(path)]
	if !ok {
		return &dotenv.Document{}, nil
	}
	data, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, fmt.Errorf(errDecodeFile, path, err)
	}
	doc, err := dotenv.ParseDocument(data)
	if err != nil {
		return nil, apperr.Wrap(apperr.CodeOutputUnreadable,
			path+" in the environment is not a .env file enbu can read", err, apperr.Params{"file": path})
	}
	return doc, nil
}

// EditVariables changes the .env file at path with edit. A file left with
// nothing in it leaves the environment.
func (c Content) EditVariables(path string, edit func(*dotenv.Document) error) error {
	doc, err := c.Document(path)
	if err != nil {
		return err
	}
	if err := edit(doc); err != nil {
		return err
	}
	data := doc.Bytes()
	if len(data) == 0 {
		delete(c, FileKey(path))
		return nil
	}
	if len(data) > MaxFileBytes {
		return FileTooLarge(path)
	}
	c[FileKey(path)] = base64.StdEncoding.EncodeToString(data)
	return c.CheckFiles(path)
}

// Display is content as a history diff shows it: the variables of the
// environment's .env file (output) by name, and its other files as
// "file:PATH" (no variable name has a ':'). The .env file itself shows
// through its variables, unless it is not a .env enbu can read.
func (c Content) Display(output string) map[string]string {
	out := map[string]string{}
	rest := c
	if doc, err := c.Document(output); err == nil {
		maps.Copy(out, doc.Values())
		rest = maps.Clone(c)
		delete(rest, FileKey(output))
	}
	for k, v := range rest {
		out[DisplayKey(k)] = v
	}
	return out
}
