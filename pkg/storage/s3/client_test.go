package s3

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

// The client signs with the keys the environment names, else with the
// profile of the shared AWS files, in the region the environment names.
func TestNewClientCredentials(t *testing.T) {
	t.Parallel()
	for _, source := range []string{"environment", "profile"} {
		t.Run(source, func(t *testing.T) {
			t.Parallel()
			env := map[string]string{"AWS_REGION": "test-region"}
			creds := filepath.Join(t.TempDir(), "credentials")
			if source == "environment" {
				env["AWS_ACCESS_KEY_ID"] = "test-key"
				env["AWS_SECRET_ACCESS_KEY"] = "test-secret"
				env["AWS_SESSION_TOKEN"] = "test-token"
			} else if err := os.WriteFile(creds, []byte("[enbu-test]\naws_access_key_id=test-key\naws_secret_access_key=test-secret\naws_session_token=test-token\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			o := storagetest.Object(storage.KindControl, "", "head", "")
			name, _ := storage.Name(o.Kind, o.Scope, o.Rev)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if (r.Method != http.MethodGet && r.Method != http.MethodHead) || r.URL.Path != "/enbu-test/workspace/revisions/"+name {
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
				}
				if !strings.Contains(r.Header.Get("Authorization"), "Credential=test-key/") ||
					!strings.Contains(r.Header.Get("Authorization"), "/test-region/s3/aws4_request") ||
					r.Header.Get("X-Amz-Security-Token") != "test-token" {
					t.Error("request did not use the selected credentials and region")
				}
				w.Header().Set("Content-Type", "application/xml")
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`<Error><Code>NoSuchKey</Code></Error>`))
			}))
			t.Cleanup(server.Close)
			file := &credentials.FileAWSCredentials{Filename: creds, Profile: "enbu-test"}
			client, err := newClient(server.URL, "", true, func(k string) string { return env[k] }, file)
			if err != nil {
				t.Fatal(err)
			}
			_, err = New(client, "enbu-test", "workspace").FetchHead(context.Background(), o.Kind, o.Scope, o.Rev)
			if !errors.Is(err, storage.ErrNotFound) {
				t.Fatalf("authenticated read: %v", err)
			}
		})
	}
}
