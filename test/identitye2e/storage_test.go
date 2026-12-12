//go:build identitye2e

package identitye2e

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/dotenv"
	"github.com/enbu-net/enbu/pkg/storage/s3"
	"github.com/minio/minio-go/v7"
)

func localStorageURL(dir string) string {
	path := "/" + strings.TrimPrefix(filepath.ToSlash(dir), "/")
	return (&url.URL{Scheme: "local", Path: path}).String()
}

func TestLocalStorageURL(t *testing.T) { //nolint:paralleltest // uses the real keyring and TPM of this machine
	for _, test := range []struct {
		dir  string
		path string
	}{
		{dir: "/tmp/enbu objects", path: "/tmp/enbu objects"},
		{dir: "C:/enbu objects", path: "/C:/enbu objects"},
		{dir: "D:/enbu/objects", path: "/D:/enbu/objects"},
	} {
		t.Run(test.dir, func(t *testing.T) {
			raw := localStorageURL(test.dir)
			u, err := url.Parse(raw)
			if err != nil {
				t.Fatal(err)
			}
			if u.Scheme != "local" || u.Host != "" || u.Opaque != "" || u.Path != test.path {
				t.Fatalf("URL %q parsed as %+v, want empty host and path %q", raw, u, test.path)
			}
		})
	}
}

// Every operation starts a new production CLI process. These workspaces have
// neither a Git repository nor GitHub credentials.
func TestStorageBackendLifecycles(t *testing.T) { //nolint:paralleltest // uses the real keyring and TPM of this machine
	fixture := newRegistry()
	registry := httptest.NewServer(fixture)
	defer registry.Close()
	host := "localhost:" + strings.Split(registry.Listener.Addr().String(), ":")[1]
	binary := buildCLI(t, host, true)
	t.Run("artifact-oci", func(t *testing.T) { artifactOCI(t, binary, fixture) })
	backends := []string{"local", "oci"}
	if os.Getenv("ENBU_TEST_S3_BUCKET") != "" {
		backends = append(backends, "s3")
	}
	for _, backend := range backends {
		t.Run(backend, func(t *testing.T) {
			alice := newHarness(t, binary, "keyring")
			switch backend {
			case "local":
				alice.storageURL = localStorageURL(filepath.Join(t.TempDir(), "objects"))
			case "s3":
				endpoint, region := os.Getenv("ENBU_TEST_S3_ENDPOINT"), os.Getenv("AWS_REGION")
				query := url.Values{}
				if region != "" {
					query.Set("region", region)
				}
				if endpoint != "" {
					query.Set("endpoint", endpoint)
					query.Set("path_style", "true")
				}
				alice.storageURL = (&url.URL{Scheme: "s3", Host: os.Getenv("ENBU_TEST_S3_BUCKET"), Path: "/cli/" + alice.repository, RawQuery: query.Encode()}).String()
				client, err := s3.NewClient(endpoint, region, endpoint != "")
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() {
					ctx, cancel := context.WithCancel(context.Background())
					defer cancel()
					bucket := os.Getenv("ENBU_TEST_S3_BUCKET")
					for object := range client.ListObjects(ctx, bucket, minio.ListObjectsOptions{Prefix: "cli/" + alice.repository + "/", Recursive: true}) {
						if object.Err != nil {
							t.Error(object.Err)
							return
						}
						if err := client.RemoveObject(ctx, bucket, object.Key, minio.RemoveObjectOptions{}); err != nil {
							t.Error(err)
						}
					}
				})
			}
			alice.initialize()
			alice.setVariable("DATABASE_URL", "first")
			assertSecret(t, alice, "first")
			id, commit := alice.version()
			alice.setVariable("DATABASE_URL", "second")
			alice.restore(id, commit)
			assertSecret(t, alice, "first")
			bob := newHarness(t, binary, "keyring")
			bob.join(alice)
			assertSecret(t, bob, "first")
			bob.unsetVariable("DATABASE_URL")
			alice.run("pull", "--yes")
			if file, err := os.ReadFile(filepath.Join(alice.dir, ".env")); err != nil || strings.Contains(string(file), "DATABASE_URL") {
				t.Fatalf("delete: %q %v", file, err)
			}
			// Moving a workspace retains its device Identity because its ID is stable.
			before := alice.run("identity", "show")["recipient"]
			moved := filepath.Join(t.TempDir(), "moved")
			if err := os.Rename(alice.dir, moved); err != nil {
				t.Fatal(err)
			}
			oldData := alice.env["XDG_DATA_HOME"]
			alice.dir = moved
			alice.env["XDG_DATA_HOME"] = strings.Replace(oldData, filepath.Dir(oldData), moved, 1)
			if after := alice.run("identity", "show")["recipient"]; after != before {
				t.Fatal("moving workspace replaced Identity")
			}
		})
	}
}

func artifactOCI(t *testing.T, binary string, fixture *registryFixture) {
	t.Helper()
	h := newHarness(t, binary, "keyring")
	h.initialize()
	repo := h.repository
	const name = "shared.bin"
	path := filepath.Join(h.dir, name)
	data := bytes.Repeat([]byte{0, 255}, 20000)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	h.run("add", name)
	sent := h.run("push")
	if sent["commit"] == "" {
		t.Fatal("no commit")
	}
	h.run("status")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, stderr, err := h.process("pull", name); err != nil {
		t.Fatal(err, string(stderr))
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatal("cold pull", err)
	}
	fixture.mu.Lock()
	defer fixture.mu.Unlock()
	if len(fixture.tags[repo]) != 2 {
		t.Fatalf("expected two root tags, got %v", fixture.tags[repo])
	}
	for tag := range fixture.tags[repo] {
		if !strings.HasPrefix(tag, "a1-control-") && !strings.HasPrefix(tag, "a1-commit-") {
			t.Fatal("tagged a dependency", tag)
		}
	}
}

func (h *cliHarness) initialize() {
	h.t.Helper()
	result := h.run("init", h.storageURL)
	workspace, ok := result["workspace"].(string)
	if !ok || workspace == "" || result["storage"] != h.storageURL {
		h.t.Fatal("init did not return the workspace descriptor")
	}
	h.workspaceID = workspace
}

// Each process reads its own local identity. Only the descriptor and the
// signed request cross the boundary between these two devices.
func (h *cliHarness) join(admin *cliHarness) {
	h.t.Helper()
	raw, err := os.ReadFile(filepath.Join(admin.dir, config.FileName))
	if err != nil {
		h.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.dir, config.FileName), raw, 0600); err != nil {
		h.t.Fatal(err)
	}
	h.workspaceID = admin.workspaceID
	out, stderr, err := h.process("member", "request")
	var req struct{ Device string }
	if err != nil || json.Unmarshal(out, &req) != nil || req.Device == "" {
		h.t.Fatal("request failed", err, string(stderr))
	}
	h.fails("pull")
	request := filepath.Join(h.t.TempDir(), "request.json")
	if err := os.WriteFile(request, out, 0600); err != nil {
		h.t.Fatal(err)
	}
	admin.run("member", "approve", request, req.Device)
}

func (h *cliHarness) version() (string, string) {
	h.t.Helper()
	out, _, err := h.process("status", "--json")
	var result struct {
		Data struct {
			Artifacts []struct {
				ID         string
				Candidates []struct{ Commit string }
			}
		}
	}
	if err != nil || json.Unmarshal(out, &result) != nil || len(result.Data.Artifacts) != 1 {
		h.t.Fatal("expected one tracked file", err)
	}
	file := result.Data.Artifacts[0]
	if len(file.Candidates) != 1 {
		h.t.Fatal("expected one candidate")
	}
	return file.ID, file.Candidates[0].Commit
}

func (h *cliHarness) restore(id, commit string) {
	h.t.Helper()
	data, stderr, err := h.process("export", id, commit, "--history")
	if err != nil {
		h.t.Fatal("historical export failed", err, string(stderr))
	}
	vars, err := dotenv.Parse(data)
	if err != nil || vars["DATABASE_URL"] != "first" {
		h.t.Fatal("did not recover the original value", err)
	}
	if err := os.WriteFile(filepath.Join(h.dir, ".env"), data, 0600); err != nil {
		h.t.Fatal(err)
	}
	h.run("push")
}
