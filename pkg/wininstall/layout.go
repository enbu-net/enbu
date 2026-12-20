// Package wininstall installs the Windows desktop app for the signed-in user:
// the app into %LOCALAPPDATA%\Programs\enbu, a Start menu shortcut, and an
// entry under Settings > Apps that uninstalls it. Nothing needs an
// administrator, and nothing is written outside the user's profile and
// HKEY_CURRENT_USER.
package wininstall

import (
	"errors"
	"strings"
)

// ErrUnsupported: installing applies to Windows only.
var ErrUnsupported = errors.New("the installer runs on Windows only")

const (
	// ExecutableName is the installed app, as in the release archive.
	ExecutableName = "enbu-desktop.exe"
	// UninstallFlag makes the installed app uninstall itself; the entry
	// under Settings > Apps runs it.
	UninstallFlag = "--uninstall"
	// ReplaceFlag starts the newly installed app; a copy still running hands
	// its window over to it by restarting.
	ReplaceFlag  = "--replace-running"
	dirName      = "enbu"
	shortcutName = "enbu.lnk"
	displayName  = "enbu"
	publisher    = "enbu"
	aboutURL     = "https://enbu.net"
)

// Layout is where an installation lives. Paths are Windows paths, joined
// with backslashes whatever OS builds them, unless a path uses only forward
// slashes (a test's temporary directory on another OS).
type Layout struct {
	// Dir holds the app and nothing else enbu writes.
	Dir string
	// Executable is the installed app.
	Executable string
	// Shortcut is the app's entry in the Start menu.
	Shortcut string
}

// NewLayout places the app in apps\enbu, apps being the per-user Programs
// folder where Windows Installer and other installers put per-user apps,
// and its shortcut in programs, the user's Start menu Programs folder.
func NewLayout(apps, programs string) Layout {
	return LayoutIn(join(apps, dirName), programs)
}

// LayoutIn places the app in dir, a folder the person chose.
func LayoutIn(dir, programs string) Layout {
	dir = strings.TrimRight(dir, `\/`)
	return Layout{
		Dir:        dir,
		Executable: join(dir, ExecutableName),
		Shortcut:   join(programs, shortcutName),
	}
}

// Moved is l with the app in dir and the same shortcut.
func (l Layout) Moved(dir string) Layout {
	moved := LayoutIn(dir, "")
	moved.Shortcut = l.Shortcut
	return moved
}

// ChosenDir is the installation directory for a folder the person picked:
// an enbu folder inside it, unless it is one already, so the app never
// shares a folder with other files.
func ChosenDir(picked string) string {
	picked = strings.TrimRight(picked, `\/`)
	base := picked[strings.LastIndexAny(picked, `\/`)+1:]
	if strings.EqualFold(base, dirName) {
		return picked
	}
	return join(picked, dirName)
}

// Registered is the installation the uninstall entry records, or def when
// there is none: the person may have installed the app elsewhere.
func Registered(sys System, def Layout) Layout {
	if dir, ok := sys.InstallLocation(); ok && dir != "" {
		return def.Moved(dir)
	}
	return def
}

// Holds reports whether executable is the installed app. Windows paths
// ignore case.
func (l Layout) Holds(executable string) bool {
	return strings.EqualFold(clean(executable), clean(l.Executable))
}

// Contains reports whether path lies inside the installation directory.
func (l Layout) Contains(path string) bool {
	return strings.HasPrefix(strings.ToLower(clean(path)), strings.ToLower(clean(l.Dir))+`\`)
}

// Value is one value of the uninstall entry: a string, or a number when
// IsNumber is set.
type Value struct {
	Name     string
	Text     string
	Number   uint32
	IsNumber bool
}

// Entry is the uninstall entry Settings > Apps lists: the app's name,
// version, icon and size, and the command that uninstalls it. size is the
// app's size in bytes.
func Entry(l Layout, version string, size int64) []Value {
	return []Value{
		{Name: "DisplayName", Text: displayName},
		{Name: "DisplayVersion", Text: strings.TrimPrefix(version, "v")},
		{Name: "Publisher", Text: publisher},
		{Name: "URLInfoAbout", Text: aboutURL},
		{Name: "DisplayIcon", Text: l.Executable + ",0"},
		{Name: "InstallLocation", Text: l.Dir},
		{Name: "UninstallString", Text: quote(l.Executable) + " " + UninstallFlag},
		{Name: "EstimatedSize", Number: kibibytes(size), IsNumber: true},
		{Name: "NoModify", Number: 1, IsNumber: true},
		{Name: "NoRepair", Number: 1, IsNumber: true},
	}
}

// ClaimsProtocol reports whether the enbu:// handler command runs the
// installed app, so uninstalling may remove it; a handler another copy of
// the app registered stays.
func (l Layout) ClaimsProtocol(command string) bool {
	exe, ok := commandExecutable(command)
	return ok && l.Holds(exe)
}

// commandExecutable is the program of a registry command line: the quoted
// path at its start.
func commandExecutable(command string) (string, bool) {
	rest, ok := strings.CutPrefix(command, `"`)
	if !ok {
		return "", false
	}
	exe, _, ok := strings.Cut(rest, `"`)
	return exe, ok && exe != ""
}

// kibibytes is size as EstimatedSize counts it, rounded up.
func kibibytes(size int64) uint32 {
	if size <= 0 {
		return 0
	}
	kib := (size + 1023) / 1024
	if kib > int64(^uint32(0)) {
		return ^uint32(0)
	}
	return uint32(kib)
}

// quote wraps a path for a command line. Windows paths cannot contain a
// double quote, so no escaping is needed.
func quote(path string) string {
	return `"` + path + `"`
}

func join(parts ...string) string {
	trimmed := make([]string, 0, len(parts))
	for i, p := range parts {
		if i > 0 {
			p = strings.TrimLeft(p, `\/`)
		}
		if i < len(parts)-1 {
			p = strings.TrimRight(p, `\/`)
		}
		trimmed = append(trimmed, p)
	}
	return strings.Join(trimmed, separator(parts[0]))
}

// separator is how path separates its names: a backslash, unless it uses
// only forward slashes.
func separator(path string) string {
	if strings.Contains(path, "/") && !strings.Contains(path, `\`) {
		return "/"
	}
	return `\`
}

func clean(path string) string {
	return strings.TrimRight(strings.ReplaceAll(path, "/", `\`), `\`)
}
