package environment

import (
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/apperr"
)

func TestCleanFilePathRefusesWhatEscapesOrRunsCode(t *testing.T) {
	t.Parallel()
	for _, path := range []string{
		"", "/etc/passwd", "../outside", "a/../../b", "./a", "a//b", "a/",
		".git/hooks/pre-commit", ".GIT/config", "sub/.git/config", ".vscode/tasks.json",
		".g\u0131t/hooks/pre-commit", ".v\u017fcode/tasks.json", ".g\u0131tignore",
		".idea/workspace.xml", ".github/workflows/x.yml", ".husky/pre-commit",
		".claude/settings.json", ".cursor/rules", ".zed/tasks.json", ".mise.toml", "sub/mise.toml",
		".tool-versions", ".pre-commit-config.yaml", "lefthook.yml",
		".envrc", "sub/.envrc", ".gitattributes", "sub/.gitmodules", ".gitignore",
		"enbu.toml", "ENBU.TOML",
		"C:/x", "a:b", `a\b`, "a*b", "a?b", "a|b", "a<b", `a"b`,
		"git.", "x ", " x", "GIT~1/config", "CON", "nul.txt", "COM1.log", "lpt9",
		"a\x00b", "a\nb", ".g\u200cit/config", ".g\u034fit/config", ".g\ufe0fit/config", "bad\xffutf8",
		strings.Repeat("a", 256), strings.Repeat("a/", 600) + "a",
	} {
		if _, err := CleanPath(path); !apperr.Is(err, apperr.CodeFilePathInvalid) {
			t.Errorf("CleanPath(%q) = %v, want file_path_invalid", path, err)
		}
	}
	for _, path := range []string{
		"cert.pem", "certs/server.key", "config/app.json", "sub/.env", ".env", ".env.prod", "日本語/鍵.pem", "a.git", ".gitlab-ci.yml",
		".g\u0131t-backup/hooks.txt", ".v\u017fcode-notes/tasks.json", ".g\u0131tignore.bak",
	} {
		if got, err := CleanPath(path); err != nil || got != path {
			t.Errorf("CleanPath(%q) = %q, %v", path, got, err)
		}
	}
	// macOS gives decomposed names; the environment keeps one form.
	if got, err := CleanPath("cafe\u0301.pem"); err != nil || got != "caf\u00e9.pem" {
		t.Errorf("NFC: got %q, %v", got, err)
	}
}

// A path comes from the environment, which any member can write: whatever it
// accepts stays inside the folder and is accepted again unchanged.
func FuzzCleanFilePath(f *testing.F) {
	for _, s := range []string{".env", "certs/a.pem", "../x", "/etc/passwd", ".git/config", "a//b", "GIT~1/x", "日本語/鍵.pem"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, path string) {
		got, err := CleanPath(path)
		if err != nil {
			return
		}
		if strings.HasPrefix(got, "/") || got == ".." || strings.HasPrefix(got, "../") || strings.Contains(got, "/../") || strings.HasSuffix(got, "/..") {
			t.Fatalf("CleanPath(%q) = %q escapes the folder", path, got)
		}
		if again, err := CleanPath(got); err != nil || again != got {
			t.Fatalf("CleanPath(%q) = %q, which cleans again to %q, %v", path, got, again, err)
		}
	})
}
