package app

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/dotenv"
	"github.com/enbu-net/enbu/pkg/merge"
	"golang.org/x/text/unicode/norm"
)

// What a file of an environment may hold.
const (
	// MaxFileBytes is the largest file an environment holds.
	MaxFileBytes = 64 << 10
	// MaxFilesBytes is the most all files of an environment hold together.
	MaxFilesBytes = 1 << 20
	// MaxFiles is the most files an environment holds.
	MaxFiles = 256

	maxFilePathBytes    = 1024
	maxFileSegmentBytes = 255
)

type EnvironmentFile struct {
	Path string `json:"path"` // slash-separated, relative to the workspace's folder
	Size int    `json:"size"`
}

// displayKey is how a person sees key: a variable of the environment's .env
// by its name, one of another key-value file as PATH:NAME, a file as
// file:PATH.
func displayKey(key string) string {
	if path, ok := strings.CutPrefix(key, filePrefix); ok {
		return "file:" + path
	}
	if path, name, ok := splitVarKey(key); ok {
		return path + ":" + name
	}
	return key
}

func fileInfos(files map[string][]byte) []EnvironmentFile {
	out := make([]EnvironmentFile, 0, len(files))
	for _, path := range slices.Sorted(maps.Keys(files)) {
		out = append(out, EnvironmentFile{Path: path, Size: len(files[path])})
	}
	return out
}

func fileDigest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// protectedSegments are folders a pull never writes into: version control,
// and editor, agent or tool settings that run commands when someone opens the
// folder, enters it or commits.
var protectedSegments = map[string]bool{
	".git": true, ".hg": true, ".svn": true, ".jj": true, ".bzr": true,
	".vscode": true, ".idea": true, ".fleet": true, ".zed": true, ".cursor": true,
	".claude": true, ".github": true, ".devcontainer": true,
	".husky": true, ".lefthook": true, ".mise": true, ".enbu-lock": true,
}

// protectedNames are file names a pull never writes, in any folder: files
// that make a tool run commands when someone enters the folder or commits, or
// change what Git does.
var protectedNames = map[string]bool{
	".envrc": true, ".gitignore": true, ".gitattributes": true, ".gitmodules": true,
	"mise.toml": true, ".mise.toml": true, ".tool-versions": true,
	".pre-commit-config.yaml": true, "lefthook.yml": true, ".lefthook.yml": true,
}

// windowsShortName matches an 8.3 short name such as GIT~1, which Windows may
// resolve to .git.
var windowsShortName = regexp.MustCompile(`~[0-9]`)

var windowsReserved = map[string]bool{"CON": true, "PRN": true, "AUX": true, "NUL": true, "CONIN$": true, "CONOUT$": true}

// cleanFilePath checks that path names a file inside the workspace's folder
// that a pull may write on every platform, and returns it in NFC. It refuses
// what could escape the folder or make another member's tools run code:
// absolute paths, "..", names Windows or macOS read as another name, and
// version control, editor settings and enbu.toml.
func cleanFilePath(path string) (string, error) {
	invalid := func(reason string) error {
		shown := path
		if !utf8.ValidString(path) || strings.ContainsFunc(path, func(r rune) bool { return !unicode.IsPrint(r) }) {
			shown = strconv.QuoteToASCII(path)
		}
		return apperr.New(apperr.CodeFilePathInvalid, fmt.Sprintf("file path %s: %s", strconv.QuoteToASCII(path), reason), apperr.Params{paramPath: shown})
	}
	if path == "" {
		return "", invalid("empty")
	}
	if !utf8.ValidString(path) {
		return "", invalid("not UTF-8")
	}
	path = norm.NFC.String(path)
	if len(path) > maxFilePathBytes {
		return "", invalid("too long")
	}
	for _, r := range path {
		// Control and default-ignorable characters (zero-width joiners and
		// variation selectors among them) can disappear in a filesystem's
		// name comparison. ':' also names an NTFS stream and '\' a folder.
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Other_Default_Ignorable_Code_Point, r) ||
			unicode.Is(unicode.Variation_Selector, r) || strings.ContainsRune(`\:*?"<>|`, r) {
			return "", invalid("has a character a file name cannot have")
		}
	}
	if strings.HasPrefix(path, "/") {
		return "", invalid("absolute")
	}
	segments := strings.Split(path, "/")
	for i, seg := range segments {
		if reason := segmentProblem(seg, i == len(segments)-1); reason != "" {
			return "", invalid(reason)
		}
	}
	if len(segments) == 1 && portableNameEqual(path, "enbu.toml") {
		return "", invalid("enbu's own file")
	}
	return path, nil
}

// segmentProblem says what is wrong with seg, one folder or file name of a
// path (the file's when last), or "" when nothing is.
func segmentProblem(seg string, last bool) string {
	switch {
	case seg == "":
		return "empty folder name"
	case seg == "." || seg == "..":
		return "leaves the folder"
	case len(seg) > maxFileSegmentBytes:
		return "name too long"
	case strings.HasSuffix(seg, ".") || strings.HasSuffix(seg, " ") || strings.HasPrefix(seg, " "):
		// Windows drops a trailing dot or space: "git." is "git".
		return "name ends with a dot or space"
	case windowsShortName.MatchString(seg):
		return "name could be a Windows short name"
	}
	stem, _, _ := strings.Cut(strings.ToUpper(seg), ".")
	if windowsReserved[stem] || (len(stem) == 4 && (strings.HasPrefix(stem, "COM") || strings.HasPrefix(stem, "LPT")) && stem[3] >= '0' && stem[3] <= '9') {
		return "reserved name on Windows"
	}
	if matchesPortableName(seg, protectedSegments) {
		return "inside a protected folder"
	}
	if last && matchesPortableName(seg, protectedNames) {
		return "protected file"
	}
	return ""
}

// portableNameEqual compares name with a protected ASCII spelling using the
// case relationships supported filesystems can apply. SimpleFold covers
// symmetric folds such as the Kelvin sign; ToUpper also covers asymmetric
// mappings such as dotless i and long s.
func portableNameEqual(name, protected string) bool {
	if utf8.RuneCountInString(name) != len(protected) {
		return false
	}
	i := 0
	for _, r := range name {
		want := rune(protected[i])
		if unicode.ToUpper(r) != unicode.ToUpper(want) {
			folded := unicode.SimpleFold(r)
			for folded != r && folded != want {
				folded = unicode.SimpleFold(folded)
			}
			if folded != want {
				return false
			}
		}
		i++
	}
	return true
}

func matchesPortableName(name string, protected map[string]bool) bool {
	for candidate := range protected {
		if portableNameEqual(name, candidate) {
			return true
		}
	}
	return false
}

func fileTooLarge(path string) error {
	return apperr.New(apperr.CodeFileTooLarge, path+" does not fit in the environment", apperr.Params{
		paramPath: path, "limit": "64 KiB", "total": "1 MiB",
	})
}

func (a *App) ListFiles(ctx context.Context, env string) (files []EnvironmentFile, err error) {
	defer apperr.NormalizeInto(&err)
	s, resolved, err := a.openEnvironment(ctx, env)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	read, err := s.readResource(ctx, s.resource(resolved.Name), true)
	if IsNotFoundError(err) {
		return []EnvironmentFile{}, nil
	}
	if err != nil {
		return nil, err
	}
	if err := conflictError(read.conflicts); err != nil {
		return nil, err
	}
	decoded, err := read.content.files()
	if err != nil {
		return nil, err
	}
	return fileInfos(decoded), nil
}

// AddFile puts data in target as the file at path, replacing the file there.
// path is relative to the workspace's folder. If that folder already holds
// exactly data at path, this device treats it as written by enbu, so the next
// pull neither asks about it nor refuses to replace it.
func (a *App) AddFile(ctx context.Context, target EnvironmentTarget, path string, data []byte) (err error) {
	defer apperr.NormalizeInto(&err)
	path, err = cleanFilePath(path)
	if err != nil {
		return err
	}
	if len(data) > MaxFileBytes {
		return fileTooLarge(path)
	}
	s, resolved, reopen, err := a.openTarget(ctx, target)
	if err != nil {
		return err
	}
	workspace, resource := s.workspace, s.resource(resolved.Name)
	encoded := base64.StdEncoding.EncodeToString(data)
	heads, err := a.changeResource(ctx, s, reopen, writeRequest{resource: resource, op: OpAdd, change: func(content envContent) error {
		if current, ok := content[fileKey(path)]; ok && current == encoded {
			return errNoChange
		}
		content[fileKey(path)] = encoded
		if err := content.checkFiles(path); err != nil {
			return err
		}
		// The file is saved here on the next pull, if it is not here
		// already: keep it out of Git before it is shared, and only once
		// it can be, so a refused file leaves .gitignore alone and a
		// .gitignore that cannot be written shares nothing.
		return a.ensureGitignoreFiles([]string{path})
	}})
	if err != nil {
		return err
	}
	a.adoptLocalFile(ctx, workspace, resource, path, data, heads)
	return nil
}

// mergeFileContents merges a file two people changed differently, line by line
// like Git (merge.Text), and a .env that way fails for variable by variable
// (dotenv.Merge): changes that do not touch the same lines or variables merge;
// anything else stays a conflict for a person.
func mergeFileContents(key, base, ours, theirs string) (string, bool) {
	if !isFileKey(key) {
		return "", false
	}
	decode := func(v string) (string, bool) {
		b, err := base64.StdEncoding.DecodeString(v)
		return string(b), err == nil
	}
	b, okB := decode(base)
	o, okO := decode(ours)
	t, okT := decode(theirs)
	if !okB || !okO || !okT {
		return "", false
	}
	merged, ok := merge.Text(b, o, t)
	if !ok {
		// Two people adding a variable each at the end of a .env touch the
		// same place; read as variables, they do not conflict.
		var m []byte
		m, ok = dotenv.Merge([]byte(b), []byte(o), []byte(t))
		merged = string(m)
	}
	if !ok || len(merged) > MaxFileBytes {
		return "", false
	}
	return base64.StdEncoding.EncodeToString([]byte(merged)), true
}
