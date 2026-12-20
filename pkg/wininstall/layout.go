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
	dirName       = "enbu"
	shortcutName  = "enbu.lnk"
	displayName   = "enbu"
	publisher     = "enbu"
	aboutURL      = "https://enbu.net"
)

// Layout is where an installation lives. Paths are Windows paths, so they
// are joined with backslashes whatever OS builds them.
type Layout struct {
	// Dir holds the app and nothing else enbu writes.
	Dir string
	// Executable is the installed app.
	Executable string
	// Shortcut is the app's entry in the Start menu.
	Shortcut string
}

// NewLayout places the app in localAppData\Programs\enbu, where Windows
// itself installs per-user apps, and its shortcut in programs, the user's
// Start menu Programs folder.
func NewLayout(localAppData, programs string) Layout {
	dir := join(localAppData, "Programs", dirName)
	return Layout{
		Dir:        dir,
		Executable: join(dir, ExecutableName),
		Shortcut:   join(programs, shortcutName),
	}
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
	return strings.Join(trimmed, `\`)
}

func clean(path string) string {
	return strings.TrimRight(strings.ReplaceAll(path, "/", `\`), `\`)
}
