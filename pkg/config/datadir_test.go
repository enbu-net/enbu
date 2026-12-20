package config

import (
	"path/filepath"
	"testing"
)

// abs makes a slash path absolute on the host, so the cases hold on Windows,
// where "/data" has no drive letter.
func abs(t *testing.T, p string) string {
	t.Helper()
	a, err := filepath.Abs(filepath.FromSlash(p))
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestDataDirIsAlwaysAbsolute(t *testing.T) {
	t.Parallel()
	homePath := abs(t, "/home/kota")
	home := func() string { return homePath }
	env := func(vars map[string]string) func(string) string {
		return func(k string) string {
			if v, ok := vars[k]; ok && v != "data" {
				return abs(t, v)
			}
			return vars[k]
		}
	}
	tests := []struct {
		name string
		goos string
		vars map[string]string
		home func() string
		want string
	}{
		{"xdg", "linux", map[string]string{"XDG_DATA_HOME": "/data"}, home, "/data/enbu"},
		// The XDG Base Directory specification says relative paths are invalid.
		{"relative xdg", "linux", map[string]string{"XDG_DATA_HOME": "data"}, home, "/home/kota/.local/share/enbu"},
		{"linux", "linux", nil, home, "/home/kota/.local/share/enbu"},
		{"darwin", "darwin", nil, home, "/home/kota/Library/Application Support/enbu"},
		{"windows", "windows", map[string]string{"LOCALAPPDATA": "/local"}, home, "/local/enbu"},
		{"windows without LOCALAPPDATA", "windows", nil, home, "/home/kota/AppData/Local/enbu"},
		{"no home", "linux", nil, func() string { return abs(t, unresolvedHome) }, filepath.Join(unresolvedHome, ".local", "share", "enbu")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := dataDir(tt.goos, env(tt.vars), tt.home)
			if want := abs(t, tt.want); got != want {
				t.Fatalf("dataDir = %q, want %q", got, want)
			}
		})
	}
}

func TestUnresolvedHomeIsAbsolute(t *testing.T) {
	t.Parallel()
	if !filepath.IsAbs(unresolvedHome) {
		t.Fatalf("unresolvedHome = %q, want an absolute path", unresolvedHome)
	}
}

func TestHomeDirWithoutHOME(t *testing.T) {
	t.Parallel()
	none := func(string) string { return "" }
	for _, goos := range []string{"linux", "darwin", "windows"} {
		if got := homeDir(goos, none); !filepath.IsAbs(got) {
			t.Fatalf("homeDir(%s) = %q, want an absolute path", goos, got)
		}
		if got := defaultDataDir(goos, none); !filepath.IsAbs(got) {
			t.Fatalf("defaultDataDir(%s) = %q, want an absolute path", goos, got)
		}
	}
}

func TestHomeDirFollowsHOME(t *testing.T) {
	t.Parallel()
	home := abs(t, "/home/kota")
	env := map[string]string{"HOME": home, "USERPROFILE": abs(t, "/Users/kota")}
	getenv := func(k string) string { return env[k] }
	if got := homeDir("linux", getenv); got != home {
		t.Fatalf("homeDir(linux) = %q, want %q", got, home)
	}
	if got := homeDir("windows", getenv); got != env["USERPROFILE"] {
		t.Fatalf("homeDir(windows) = %q, want %q", got, env["USERPROFILE"])
	}
}

func TestDefaultDataDirIgnoresXDGDataHome(t *testing.T) {
	t.Parallel()
	env := map[string]string{"HOME": abs(t, "/home/kota"), "XDG_DATA_HOME": abs(t, "/elsewhere")}
	getenv := func(k string) string { return env[k] }
	if got, want := defaultDataDir("linux", getenv), filepath.Join(env["HOME"], ".local", "share", appDir); got != want {
		t.Fatalf("defaultDataDir with XDG_DATA_HOME = %q, want %q", got, want)
	}
}

func TestLogDirFollowsEachOS(t *testing.T) {
	t.Parallel()
	homePath := abs(t, "/home/kota")
	home := func() string { return homePath }
	tests := []struct {
		name string
		goos string
		vars map[string]string
		want string
	}{
		{"linux", "linux", nil, "/home/kota/.local/state/enbu/logs"},
		{"linux xdg state", "linux", map[string]string{"XDG_STATE_HOME": abs(t, "/state")}, "/state/enbu/logs"},
		// The XDG Base Directory specification says relative paths are invalid.
		{"linux relative xdg state", "linux", map[string]string{"XDG_STATE_HOME": "state"}, "/home/kota/.local/state/enbu/logs"},
		{"freebsd", "freebsd", nil, "/home/kota/.local/state/enbu/logs"},
		{"linux ignores xdg data", "linux", map[string]string{"XDG_DATA_HOME": abs(t, "/data")}, "/home/kota/.local/state/enbu/logs"},
		{"darwin", "darwin", map[string]string{"XDG_STATE_HOME": abs(t, "/state")}, "/home/kota/Library/Logs/enbu"},
		{"windows", "windows", map[string]string{"LOCALAPPDATA": abs(t, "/local")}, "/local/enbu/logs"},
		{"windows ignores xdg data", "windows", map[string]string{"LOCALAPPDATA": abs(t, "/local"), "XDG_DATA_HOME": abs(t, "/data")}, "/local/enbu/logs"},
		{"windows without LOCALAPPDATA", "windows", nil, "/home/kota/AppData/Local/enbu/logs"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := logDir(tt.goos, func(k string) string { return tt.vars[k] }, home)
			if want := abs(t, tt.want); got != want {
				t.Fatalf("logDir = %q, want %q", got, want)
			}
		})
	}
}

func TestLogDirIsAbsoluteWithoutHOME(t *testing.T) {
	t.Parallel()
	if got := LogDir(nil); !filepath.IsAbs(got) {
		t.Fatalf("LogDir = %q, want an absolute path", got)
	}
}
