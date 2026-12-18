package app

import (
	"context"
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/storage"
)

func TestParseStorageURLOptions(t *testing.T) {
	t.Parallel()
	tests := []struct {
		raw  string
		want storageLocation
	}{
		{"oci://ghcr.io/team/app-enbu", storageLocation{Scheme: "oci", Host: "ghcr.io", Path: "/team/app-enbu"}},
		{"oci://localhost:5000/team/app?plain_http=true", storageLocation{Scheme: "oci", Host: "localhost:5000", Path: "/team/app", PlainHTTP: true}},
		{"s3://bucket/team?region=ap-northeast-1", storageLocation{Scheme: "s3", Host: "bucket", Path: "/team", Region: "ap-northeast-1"}},
		{"s3://bucket/team?endpoint=https://minio.example:9000&path_style=true", storageLocation{Scheme: "s3", Host: "bucket", Path: "/team", Endpoint: "https://minio.example:9000", PathStyle: true}},
	}
	for _, tt := range tests {
		got, err := parseStorageURL(tt.raw)
		if err != nil || got != tt.want {
			t.Errorf("parseStorageURL(%q) = %+v, %v; want %+v", tt.raw, got, err, tt.want)
		}
		if tt.want.Scheme == "oci" && got.ref() != tt.want.Host+tt.want.Path {
			t.Errorf("ref of %q = %q", tt.raw, got.ref())
		}
	}
}

// TestParseStorageURLRefusesWhatItDoesNotKnow: the URL is shared in enbu.artifact.json
// and invite codes, so it holds no credentials, and an option a backend does
// not read is refused rather than silently ignored.
func TestParseStorageURLRefusesWhatItDoesNotKnow(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{
		"s3://key:secret@bucket/team",
		"s3://bucket/team?access_key=AKIA",
		"s3://bucket/team?region=a&region=b",
		"s3://bucket/team?region=",
		"s3://bucket/team?path_style=yes",
		"s3://bucket/team?endpoint=ftp://example.com",
		"s3://bucket/team?endpoint=https://user:pass@example.com",
		"s3://bucket/team?endpoint=https://example.com?x=1",
		"s3://bucket/team?plain_http=true",
		"oci://registry.example/team?region=x",
		"oci://ghcr.io/team/app?plain_http=true",
		"oci://GHCR.io/team/app?plain_http=true",
		"oci://registry.example/team#fragment",
		"local:///tmp/store?x=1",
	} {
		if _, err := parseStorageURL(raw); !apperr.Is(err, apperr.CodeInvalidArgument) {
			t.Errorf("parseStorageURL(%q) error = %v, want invalid_argument", raw, err)
		}
	}
}

// Host names are case-insensitive, so GHCR.io must get ghcr.io's handling.
func TestParseStorageURLLowercasesTheHost(t *testing.T) {
	t.Parallel()
	loc, err := parseStorageURL("oci://GHCR.io/Team/App")
	if err != nil {
		t.Fatal(err)
	}
	if loc.Host != "ghcr.io" || loc.Path != "/Team/App" {
		t.Fatalf("location = %+v", loc)
	}
}

func TestGHCRPruneCredentialIsSeparateAndLazy(t *testing.T) {
	t.Parallel()
	prompts := 0
	a := &App{
		Runtime: Runtime{GHCRDeleteToken: func() (string, error) {
			prompts++
			// Stop here: no Packages API request.
			return "", context.Canceled
		}},
		TokenProvider: func() (string, string, error) { return "", "", errSignedOut },
	}
	store, err := a.openStorage("oci://ghcr.io/team/app-enbu")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.ociCredential("ghcr.io")(t.Context(), "ghcr.io"); !apperr.Is(err, apperr.CodeNotAuthenticated) {
		t.Fatalf("registry: %v", err)
	}
	if prompts != 0 {
		t.Fatal("opening the store or requesting a registry credential prompted for deletion")
	}
	err = store.Delete(t.Context(), storage.ArtifactCommit, storage.Sum([]byte("fixture")))
	if !errors.Is(err, context.Canceled) || prompts != 1 {
		t.Fatalf("Packages prompts = %d, err = %v", prompts, err)
	}
}

func TestUsesGitHubLogin(t *testing.T) {
	t.Parallel()
	for raw, want := range map[string]bool{
		"oci://ghcr.io/team/app-enbu": true,
		"oci://GHCR.io/team/app-enbu": true,
		"oci://registry.example/team": false,
		"s3://ghcr.io/team":           false,
		"oci://user:pw@ghcr.io/team":  false,
		"":                            false,
	} {
		if got := UsesGitHubLogin(raw); got != want {
			t.Errorf("UsesGitHubLogin(%q) = %v, want %v", raw, got, want)
		}
	}
}

func TestGHCRPackage(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		url, owner, pkg string
		ok              bool
	}{
		{"oci://ghcr.io/team/app-enbu", "team", "app-enbu", true},
		{"oci://GHCR.io/team/app-enbu", "team", "app-enbu", true},
		{"oci://ghcr.io/team", "", "", false},
		{"oci://registry.example/team/app-enbu", "", "", false},
		{"s3://ghcr.io/team/app-enbu", "", "", false},
		{"oci://ghcr.io/team/app-enbu?plain_http=true", "", "", false},
	} {
		owner, pkg, ok := GHCRPackage(tc.url)
		if owner != tc.owner || pkg != tc.pkg || ok != tc.ok {
			t.Errorf("GHCRPackage(%s) = %q %q %t", tc.url, owner, pkg, ok)
		}
		if UsesGitHubLogin(tc.url) != (tc.ok || tc.url == "oci://ghcr.io/team") {
			t.Errorf("UsesGitHubLogin(%s) disagrees", tc.url)
		}
	}
}

// An oci:// URL without a registry and a repository path names nothing, and
// one that is no valid repository name (upper case, a tag) cannot be opened:
// both are the URL's mistake, which the person is told how to fix.
func TestStorageURLThatNamesNoRepository(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{"oci://", "oci:/", "oci:///team/app", "oci://registry.example", "oci://registry.example/"} {
		_, err := parseStorageURL(raw)
		if !apperr.Is(err, apperr.CodeStorageURLInvalid) {
			t.Errorf("parseStorageURL(%q) error = %v, want storage_url_invalid", raw, err)
		}
		if code := apperr.ExitCode(err); code != 2 {
			t.Errorf("parseStorageURL(%q) exit code = %d, want 2", raw, code)
		}
	}
	// A bad option is reported as one, even on a URL that names no repository.
	for _, raw := range []string{"oci://registry.example?plain_http=false", "oci://?colour=blue"} {
		if _, err := parseStorageURL(raw); !apperr.Is(err, apperr.CodeInvalidArgument) {
			t.Errorf("parseStorageURL(%q) error = %v, want invalid_argument", raw, err)
		}
	}
	a := &App{}
	for _, raw := range []string{"oci://registry.example/Team/App?plain_http=true", "oci://registry.example/team/app:v1?plain_http=true"} {
		loc, err := parseStorageURL(raw)
		if err != nil {
			t.Fatal(raw, err)
		}
		if _, err := a.openBackend(loc); !apperr.Is(err, apperr.CodeStorageURLInvalid) {
			t.Errorf("openBackend(%q) error = %v, want storage_url_invalid", raw, err)
		}
	}
}
