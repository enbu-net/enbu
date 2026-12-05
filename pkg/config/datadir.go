package config

import (
	"os"
	"os/user"
	"path/filepath"
	"runtime"
)

// DataDir is enbu's per-user data directory. It is always absolute: a relative
// path would put identities and checkpoints under the working directory, which
// is usually a Git repository. XDG_DATA_HOME is used only when absolute, as the
// XDG Base Directory specification requires. getenv reads the process
// environment (os.Getenv in main); nil reads nothing.
func DataDir(getenv func(string) string) string {
	getenv = orEmpty(getenv)
	return dataDir(runtime.GOOS, getenv, func() string { return homeDir(runtime.GOOS, getenv) })
}

func dataDir(goos string, getenv func(string) string, home func() string) string {
	if xdg := getenv("XDG_DATA_HOME"); filepath.IsAbs(xdg) {
		return filepath.Join(xdg, appDir)
	}
	switch goos {
	case "darwin":
		return filepath.Join(home(), "Library", "Application Support", appDir)
	case "windows":
		if local := getenv("LOCALAPPDATA"); filepath.IsAbs(local) {
			return filepath.Join(local, appDir)
		}
		return filepath.Join(home(), "AppData", "Local", appDir)
	default:
		return filepath.Join(home(), ".local", "share", appDir)
	}
}

// unresolvedHome stands in for a home directory that cannot be found. It is
// absolute, so nothing lands in the working directory, and it does not exist,
// so reads find nothing and writes fail instead of going somewhere unexpected.
// On Windows it sits on the drive of the temporary directory, because a path
// without a drive letter is not absolute there.
var unresolvedHome = filepath.VolumeName(os.TempDir()) + string(filepath.Separator) + "nonexistent"

// homeDir is the user's home directory: $HOME (%USERPROFILE% on Windows)
// when it is absolute, otherwise the home directory in the user database,
// which cron jobs, some services and `env -i` still have when HOME is unset.
func homeDir(goos string, getenv func(string) string) string {
	name := "HOME"
	if goos == "windows" {
		name = "USERPROFILE"
	}
	if home := getenv(name); filepath.IsAbs(home) {
		return home
	}
	if u, err := user.Current(); err == nil && filepath.IsAbs(u.HomeDir) {
		return u.HomeDir
	}
	return unresolvedHome
}

// DefaultDataDir is the data directory DataDir names when XDG_DATA_HOME is
// not set.
func DefaultDataDir(getenv func(string) string) string {
	return defaultDataDir(runtime.GOOS, orEmpty(getenv))
}

func orEmpty(getenv func(string) string) func(string) string {
	if getenv == nil {
		return func(string) string { return "" }
	}
	return getenv
}

func defaultDataDir(goos string, getenv func(string) string) string {
	return dataDir(goos, func(name string) string {
		if name == "XDG_DATA_HOME" {
			return ""
		}
		return getenv(name)
	}, func() string { return homeDir(goos, getenv) })
}

// appDir names enbu's folder in the OS data directory.
const appDir = "enbu"
