//go:build windows || darwin

package app

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriteFileRefusesNativeProtectedAliases(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		protected string
		alias     string
		sink      string
		directory bool
	}{
		{"Git directory", ".git", ".g\u0131t/hooks/pre-commit", ".git/hooks/pre-commit", true},
		{"VS Code directory", ".vscode", ".v\u017fcode/tasks.json", ".vscode/tasks.json", true},
		{"Git ignore file", ".gitignore", ".g\u0131tignore", ".gitignore", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			protected := filepath.Join(dir, tc.protected)
			if tc.directory {
				if err := os.Mkdir(protected, 0o700); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(protected, []byte("keep\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			first, _, _ := strings.Cut(tc.alias, "/")
			if _, err := os.Lstat(filepath.Join(dir, first)); errors.Is(err, fs.ErrNotExist) {
				t.Skip("filesystem does not equate this Unicode spelling")
			} else if err != nil {
				t.Fatal(err)
			}
			root, err := os.OpenRoot(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			if _, err := writeFile(root, tc.alias, []byte("replace\n"), "", true); !errors.Is(err, errFileInTheWay) {
				t.Fatalf("writeFile(%q) = %v, want file in the way", tc.alias, err)
			}
			if tc.directory {
				if _, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(tc.sink))); !errors.Is(err, fs.ErrNotExist) {
					t.Fatalf("protected target exists: %v", err)
				}
			} else {
				if got, err := os.ReadFile(protected); err != nil || string(got) != "keep\n" {
					t.Fatalf("protected file = %q, %v", got, err)
				}
			}
		})
	}
}
