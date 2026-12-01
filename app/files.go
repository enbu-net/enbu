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

// An environment keeps files next to its variables, each under the reserved
// key enbu:file:PATH holding the file's bytes in standard base64. So a file is
// encrypted, signed, merged and kept in history like a variable: two people
// changing one file differently is a conflict a person settles, and a change
// to another file or variable merges.
const (
	filePrefix = metaPrefix + "file:"

	// MaxFileBytes is the largest file an environment holds.
	MaxFileBytes = 64 << 10
	// MaxFilesBytes is the most all files of an environment hold together.
	MaxFilesBytes = 1 << 20
	// MaxFiles is the most files an environment holds.
	MaxFiles = 256

	maxFilePathBytes    = 1024
	maxFileSegmentBytes = 255
)

// FileKeyPrefix starts the key of a file in an environment's content, as a
// conflict names it.
const FileKeyPrefix = filePrefix

func isFileKey(key string) bool { return strings.HasPrefix(key, filePrefix) }

func fileKey(path string) string { return filePrefix + path }

// isEnvMetaKey reports whether key describes the environment itself (its
// name, its deletion) rather than its content.
func isEnvMetaKey(key string) bool { return isMetaKey(key) && !isFileKey(key) }

// withoutEnvMeta is an environment's content: its variables and files.
func withoutEnvMeta(m map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		if !isEnvMetaKey(k) {
			out[k] = v
		}
	}
	return out
}

// EnvironmentFile is one file an environment holds.
type EnvironmentFile struct {
	Path string `json:"path"` // slash-separated, relative to the workspace's folder
	Size int    `json:"size"`
}

// filesOf decodes the files of an environment's content, by path.
func filesOf(m map[string]string) (map[string][]byte, error) {
	out := map[string][]byte{}
	var total int
	for k, v := range m {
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
			return nil, apperr.New(apperr.CodeFilePathInvalid, fmt.Sprintf("file path %s: not in NFC", strconv.QuoteToASCII(path)), apperr.Params{"path": clean})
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

// displayKeys is content as a history diff shows it: the variables of the
// environment's .env file (output) by name, and its other files as
// "file:PATH" (no variable name has a ':'). The .env file itself shows
// through its variables, unless it is not a .env enbu can read.
func displayKeys(content map[string]string, output string) map[string]string {
	out := map[string]string{}
	if doc, err := variablesDocument(content, output); err == nil {
		maps.Copy(out, doc.Values())
		content = maps.Clone(content)
		delete(content, fileKey(output))
	}
	for k, v := range content {
		out[displayKey(k)] = v
	}
	return out
}

// displayKey is how a person sees key: a variable by its name, a file as
// file:PATH.
func displayKey(key string) string {
	if path, ok := strings.CutPrefix(key, filePrefix); ok {
		return "file:" + path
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

// protectedSegments are folders a pull never writes into, compared in lower
// case: version control and editor or tool settings that run commands.
var protectedSegments = map[string]bool{
	".git": true, ".hg": true, ".svn": true, ".jj": true, ".bzr": true,
	".vscode": true, ".idea": true, ".github": true, ".devcontainer": true,
	".husky": true, ".enbu-lock": true,
}

// protectedNames are file names a pull never writes, in any folder: files
// that make a tool run commands or change what Git does.
var protectedNames = map[string]bool{
	".envrc": true, ".gitignore": true, ".gitattributes": true, ".gitmodules": true,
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
		return apperr.New(apperr.CodeFilePathInvalid, fmt.Sprintf("file path %s: %s", strconv.QuoteToASCII(path), reason), apperr.Params{"path": shown})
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
		// Control and format characters (zero-width joiners among them, which
		// macOS ignores in names) and what Windows does not allow in a name;
		// ':' also names an NTFS stream and '\' a folder.
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || strings.ContainsRune(`\:*?"<>|`, r) {
			return "", invalid("has a character a file name cannot have")
		}
	}
	if strings.HasPrefix(path, "/") {
		return "", invalid("absolute")
	}
	segments := strings.Split(path, "/")
	for i, seg := range segments {
		switch {
		case seg == "":
			return "", invalid("empty folder name")
		case seg == "." || seg == "..":
			return "", invalid("leaves the folder")
		case len(seg) > maxFileSegmentBytes:
			return "", invalid("name too long")
		case strings.HasSuffix(seg, ".") || strings.HasSuffix(seg, " ") || strings.HasPrefix(seg, " "):
			// Windows drops a trailing dot or space: "git." is "git".
			return "", invalid("name ends with a dot or space")
		case windowsShortName.MatchString(seg):
			return "", invalid("name could be a Windows short name")
		}
		stem, _, _ := strings.Cut(strings.ToUpper(seg), ".")
		if windowsReserved[stem] || (len(stem) == 4 && (strings.HasPrefix(stem, "COM") || strings.HasPrefix(stem, "LPT")) && stem[3] >= '0' && stem[3] <= '9') {
			return "", invalid("reserved name on Windows")
		}
		lower := strings.ToLower(seg)
		if protectedSegments[lower] {
			return "", invalid("inside a protected folder")
		}
		if i == len(segments)-1 && protectedNames[lower] {
			return "", invalid("protected file")
		}
	}
	if len(segments) == 1 && strings.ToLower(path) == "enbu.toml" {
		return "", invalid("enbu's own file")
	}
	return path, nil
}

// checkFiles refuses content whose files exceed what an environment holds.
func checkFiles(secrets map[string]string, changed string) error {
	var count, total int
	for k, v := range secrets {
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

func fileTooLarge(path string) error {
	return apperr.New(apperr.CodeFileTooLarge, fmt.Sprintf("%s does not fit in the environment", path), apperr.Params{
		"path": path, "limit": "64 KiB", "total": "1 MiB",
	})
}

// ListFiles returns the files env holds.
func (a *App) ListFiles(ctx context.Context, env string) (files []EnvironmentFile, err error) {
	defer apperr.NormalizeInto(&err)
	s, resolved, err := a.openEnvironment(ctx, env)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	read, err := s.readResource(ctx, s.resource(resolved.Name), nil, true)
	if IsNotFoundError(err) {
		return []EnvironmentFile{}, nil
	}
	if err != nil {
		return nil, err
	}
	if err := conflictError(read.conflicts); err != nil {
		return nil, err
	}
	decoded, err := filesOf(read.secrets)
	if err != nil {
		return nil, err
	}
	return fileInfos(decoded), nil
}

// AddFile puts data in env as the file at path, replacing the file there.
// path is relative to the workspace's folder. If that folder already holds
// exactly data at path, this device treats it as written by enbu, so the next
// pull neither asks about it nor refuses to replace it.
func (a *App) AddFile(ctx context.Context, env, path string, data []byte) (err error) {
	defer apperr.NormalizeInto(&err)
	return a.addFile(ctx, env, nil, path, data)
}

// AddFileAt is AddFile for the environment a frontend showed (see AddSecretAt).
func (a *App) AddFileAt(ctx context.Context, target EnvironmentTarget, path string, data []byte) (err error) {
	defer apperr.NormalizeInto(&err)
	if err := checkTarget(target); err != nil {
		return err
	}
	return a.addFile(ctx, target.Environment, &target, path, data)
}

func (a *App) addFile(ctx context.Context, env string, expected *EnvironmentTarget, path string, data []byte) error {
	path, err := cleanFilePath(path)
	if err != nil {
		return err
	}
	if len(data) > MaxFileBytes {
		return fileTooLarge(path)
	}
	s, resolved, reopen, err := a.openTarget(ctx, env, expected)
	if err != nil {
		return err
	}
	workspace, resource := s.workspace, s.resource(resolved.Name)
	encoded := base64.StdEncoding.EncodeToString(data)
	heads, err := a.changeResourceHeads(ctx, s, reopen, resource, opAdd, nil, nil, nil, func(secrets map[string]string) error {
		if current, ok := secrets[fileKey(path)]; ok && current == encoded {
			return errNoChange
		}
		secrets[fileKey(path)] = encoded
		return checkFiles(secrets, path)
	})
	if err != nil {
		return err
	}
	a.adoptLocalFile(ctx, workspace, resource, path, data, heads)
	return nil
}

// DeleteFile removes the file at path from env. A later pull removes the
// copy it wrote, unless someone changed it since.
func (a *App) DeleteFile(ctx context.Context, env, path string) (err error) {
	defer apperr.NormalizeInto(&err)
	return a.deleteFile(ctx, env, nil, path)
}

// DeleteFileAt is DeleteFile for the environment a frontend showed (see AddSecretAt).
func (a *App) DeleteFileAt(ctx context.Context, target EnvironmentTarget, path string) (err error) {
	defer apperr.NormalizeInto(&err)
	if err := checkTarget(target); err != nil {
		return err
	}
	return a.deleteFile(ctx, target.Environment, &target, path)
}

func (a *App) deleteFile(ctx context.Context, env string, expected *EnvironmentTarget, path string) error {
	path = norm.NFC.String(path)
	return a.changeSecretAt(ctx, env, expected, opDelete, func(secrets map[string]string) error {
		if _, ok := secrets[fileKey(path)]; !ok {
			return apperr.New(apperr.CodeFileMissing, fmt.Sprintf("file %s is not in the environment", strconv.QuoteToASCII(path)), apperr.Params{"path": path})
		}
		delete(secrets, fileKey(path))
		return nil
	})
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
