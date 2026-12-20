//go:build windows

package wininstall

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows/registry"
)

// testWindows is the real System writing below a throwaway key of
// HKEY_CURRENT_USER, which the test deletes afterwards.
func testWindows(t *testing.T) Windows {
	t.Helper()
	suffix := make([]byte, 8)
	if _, err := rand.Read(suffix); err != nil {
		t.Fatal(err)
	}
	prefix := `Software\enbu-test-` + hex.EncodeToString(suffix)
	t.Cleanup(func() { deleteTree(t, prefix) })
	return Windows{prefix: prefix}
}

func deleteTree(t *testing.T, key string) {
	t.Helper()
	k, err := registry.OpenKey(registry.CURRENT_USER, key, registry.ENUMERATE_SUB_KEYS)
	if err != nil {
		return
	}
	names, err := k.ReadSubKeyNames(-1)
	_ = k.Close()
	if err != nil {
		t.Errorf("listing %s: %v", key, err)
	}
	for _, name := range names {
		deleteTree(t, key+`\`+name)
	}
	if err := registry.DeleteKey(registry.CURRENT_USER, key); err != nil {
		t.Errorf("deleting %s: %v", key, err)
	}
}

func TestWindowsInstallAndUninstall(t *testing.T) {
	t.Parallel()
	sys := testWindows(t)
	root := t.TempDir()
	l := LayoutIn(filepath.Join(root, "Programs", dirName), root)
	if _, ok := sys.EntryVersion(); ok {
		t.Fatal("a fresh key has an entry")
	}
	if err := Install(sys, l, strings.NewReader("app"), "v1.2.3", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if version, ok := sys.EntryVersion(); !ok || version != "1.2.3" {
		t.Fatalf("EntryVersion = %q, %v", version, ok)
	}
	if dir, ok := sys.InstallLocation(); !ok || !strings.EqualFold(dir, l.Dir) {
		t.Fatalf("InstallLocation = %q, %v; want %s", dir, ok, l.Dir)
	}
	if info, err := os.Stat(l.Shortcut); err != nil || info.Size() == 0 {
		t.Fatalf("the shortcut was not saved: %v", err)
	}

	command := `"` + l.Executable + `" "%1"`
	k, _, err := registry.CreateKey(registry.CURRENT_USER, sys.key(protocolCommandKey), registry.SET_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	if err := k.SetStringValue("", command); err != nil {
		t.Fatal(err)
	}
	_ = k.Close()
	if got, ok := sys.ProtocolCommand(); !ok || got != command {
		t.Fatalf("ProtocolCommand = %q, %v", got, ok)
	}

	if err := Uninstall(sys, l, filepath.Join(root, "elsewhere.exe"), t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if _, ok := sys.EntryVersion(); ok {
		t.Error("the entry remains")
	}
	if _, ok := sys.ProtocolCommand(); ok {
		t.Error("the enbu:// handler remains")
	}
	if _, err := registry.OpenKey(registry.CURRENT_USER, sys.key(protocolKey), registry.QUERY_VALUE); err == nil {
		t.Error("the enbu:// key remains")
	}
	for _, path := range []string{l.Shortcut, l.Dir} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("%s remains: %v", path, err)
		}
	}
}

func TestExtendedForm(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		`C:\Users\a\enbu.exe`:     `\\?\C:\Users\a\enbu.exe`,
		`\\server\share\enbu.exe`: `\\?\UNC\server\share\enbu.exe`,
		`\\?\C:\already\enbu.exe`: `\\?\C:\already\enbu.exe`,
		`\\.\C:\device\enbu.exe`:  `\\.\C:\device\enbu.exe`,
	} {
		if got := extendedForm(in); got != want {
			t.Errorf("extendedForm(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRenameNoReplaceReturnsFromBeyondMaxPath(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	deep := filepath.Join(dir, strings.Repeat("d", 120), strings.Repeat("e", 120), strings.Repeat("f", 120))
	if err := os.MkdirAll(deep, 0o700); err != nil {
		t.Fatal(err)
	}
	from, to := filepath.Join(deep, ExecutableName), filepath.Join(dir, ExecutableName)
	if err := os.WriteFile(from, []byte("app"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := renameNoReplace(from, to); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(to); err != nil || string(got) != "app" {
		t.Fatalf("restored app = %q, %v", got, err)
	}
}
