package environment

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/enbu-net/enbu/pkg/apperr"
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

// protectedSegments are folders a pull never writes into, compared in lower
// case: version control, and editor, agent or tool settings that run commands
// when someone opens the folder, enters it or commits.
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

// CleanPath checks that path names a file inside the workspace's folder
// that a pull may write on every platform, and returns it in NFC. It refuses
// what could escape the folder or make another member's tools run code:
// absolute paths, "..", names Windows or macOS read as another name, and
// version control, editor settings and enbu.toml.
func CleanPath(path string) (string, error) {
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
		if reason := segmentProblem(seg, i == len(segments)-1); reason != "" {
			return "", invalid(reason)
		}
	}
	if len(segments) == 1 && strings.EqualFold(path, "enbu.toml") {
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
	lower := strings.ToLower(seg)
	if protectedSegments[lower] {
		return "inside a protected folder"
	}
	if last && protectedNames[lower] {
		return "protected file"
	}
	return ""
}

func FileTooLarge(path string) error {
	return apperr.New(apperr.CodeFileTooLarge, path+" does not fit in the environment", apperr.Params{
		paramPath: path, "limit": "64 KiB", "total": "1 MiB",
	})
}
