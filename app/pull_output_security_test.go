package app

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestPullReplacesOutputWithoutFollowingLinks(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"regular", "hardlink", "symlink"} {
		for _, replace := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/replace-%t", kind, replace), func(t *testing.T) {
				t.Parallel()

				a := newAlice(t)
				path := filepath.Join(a.RepositoryDir, ".env")
				target := filepath.Join(t.TempDir(), "unrelated-file")
				original := []byte("LOCAL_ONLY=personal\n")
				if err := os.WriteFile(target, original, 0o644); err != nil {
					t.Fatal(err)
				}
				switch kind {
				case "regular":
					if err := os.WriteFile(path, original, 0o644); err != nil {
						t.Fatal(err)
					}
				case "hardlink":
					if err := os.Link(target, path); err != nil {
						t.Fatal(err)
					}
				case "symlink":
					if err := os.Symlink(target, path); err != nil {
						if runtime.GOOS == "windows" {
							t.Skipf("symlink privilege unavailable: %v", err)
						}
						t.Fatal(err)
					}
				}
				written, err := a.PullToFolder(t.Context(), "default", PullOptions{Replace: replace, ConfirmAll: true})
				if err != nil {
					t.Fatal(err)
				}
				// A file enbu did not write is replaced only on request, and
				// a link never: the pull leaves it alone and says so.
				if kind == "symlink" || !replace {
					if !slices.Equal(written.Files.Blocked, []string{".env"}) {
						t.Fatalf("pull = %+v, want .env blocked", written.Files)
					}
					if kind == "symlink" {
						if info, err := os.Lstat(path); err != nil || info.Mode()&os.ModeSymlink == 0 {
							t.Fatalf("the link was replaced: %v %v", info, err)
						}
					} else if data, err := os.ReadFile(path); err != nil || string(data) != string(original) {
						t.Fatalf("a file enbu did not write changed: %q %v", data, err)
					}
				} else {
					info, err := os.Lstat(path)
					if err != nil || !info.Mode().IsRegular() {
						t.Fatalf("output is not a regular file: info=%v err=%v", info, err)
					}
					if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
						t.Errorf("secret output permissions = %o, want 600", info.Mode().Perm())
					}
					data, err := os.ReadFile(path)
					if err != nil || !strings.Contains(string(data), "KEY=") || strings.Contains(string(data), "LOCAL_ONLY=") {
						t.Errorf("--replace did not write the environment's .env: %q %v", data, err)
					}
				}
				got, err := os.ReadFile(target)
				if err != nil || string(got) != string(original) {
					t.Errorf("pull modified an unrelated linked file: err=%v", err)
				}
			})
		}
	}
}
