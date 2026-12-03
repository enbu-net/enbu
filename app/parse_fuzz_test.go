package app

import (
	"strings"
	"testing"
)

// A path comes from the environment, which any member can write: whatever it
// accepts stays inside the folder and is accepted again unchanged.
func FuzzCleanFilePath(f *testing.F) {
	for _, s := range []string{".env", "certs/a.pem", "../x", "/etc/passwd", ".git/config", "a//b", "GIT~1/x", "日本語/鍵.pem"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, path string) {
		got, err := cleanFilePath(path)
		if err != nil {
			return
		}
		if strings.HasPrefix(got, "/") || got == ".." || strings.HasPrefix(got, "../") || strings.Contains(got, "/../") || strings.HasSuffix(got, "/..") {
			t.Fatalf("cleanFilePath(%q) = %q escapes the folder", path, got)
		}
		if again, err := cleanFilePath(got); err != nil || again != got {
			t.Fatalf("cleanFilePath(%q) = %q, which cleans again to %q, %v", path, got, again, err)
		}
	})
}

// An invite code is pasted from a chat: it never panics, and one it accepts
// names a workspace and its trust root.
func FuzzParseInviteCode(f *testing.F) {
	f.Add("enbu1-")
	f.Add("")
	f.Fuzz(func(t *testing.T, code string) {
		cfg, err := ParseInviteCode(code)
		if err == nil && (cfg.WorkspaceID == "" || cfg.ControlGenesis == "" || cfg.Storage == "") {
			t.Fatalf("ParseInviteCode(%q) accepted an incomplete workspace: %+v", code, cfg)
		}
	})
}

func FuzzParseStorageURL(f *testing.F) {
	for _, s := range []string{"oci://ghcr.io/acme/app-enbu", "s3://bucket/team?region=eu-west-1&path_style=true", "oci://localhost:5000/x?plain_http=true", "http://x", ""} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		_, _ = parseStorageURL(raw)
	})
}
