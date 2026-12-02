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

func TestHomeDirWithoutHOME(t *testing.T) { //nolint:paralleltest // sets environment variables
	t.Setenv("HOME", "")
	t.Setenv("USERPROFILE", "")
	if got := homeDir(); !filepath.IsAbs(got) {
		t.Fatalf("homeDir() = %q, want an absolute path", got)
	}
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("LOCALAPPDATA", "")
	if got := DataDir(); !filepath.IsAbs(got) {
		t.Fatalf("DataDir() = %q, want an absolute path", got)
	}
}

func TestDefaultDataDirIgnoresXDGDataHome(t *testing.T) { //nolint:paralleltest // sets environment variables
	t.Setenv("XDG_DATA_HOME", "")
	want := DataDir()
	t.Setenv("XDG_DATA_HOME", filepath.Join(t.TempDir(), "elsewhere"))
	if got := DefaultDataDir(); got != want {
		t.Fatalf("DefaultDataDir() with XDG_DATA_HOME = %q, want %q", got, want)
	}
	if DataDir() == want {
		t.Fatal("DataDir() ignored XDG_DATA_HOME")
	}
}
