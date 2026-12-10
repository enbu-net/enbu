package app

import (
	"testing"
)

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
