//go:build identitye2e

package identitye2e

import (
	"bytes"
	"context"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/config"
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
			cfg, err := config.LoadProjectFrom(alice.dir)
			if err != nil {
				t.Fatal(err)
			}
			switch backend {
			case "local":
				cfg.Storage = localStorageURL(filepath.Join(t.TempDir(), "objects"))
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
				cfg.Storage = (&url.URL{Scheme: "s3", Host: os.Getenv("ENBU_TEST_S3_BUCKET"), Path: "/cli/" + cfg.WorkspaceID, RawQuery: query.Encode()}).String()
				client, err := s3.NewClient(endpoint, region, endpoint != "")
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() {
					ctx, cancel := context.WithCancel(context.Background())
					defer cancel()
					bucket := os.Getenv("ENBU_TEST_S3_BUCKET")
					for object := range client.ListObjects(ctx, bucket, minio.ListObjectsOptions{Prefix: "cli/" + cfg.WorkspaceID + "/", Recursive: true}) {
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
			if err := config.SaveProjectTo(alice.dir, cfg); err != nil {
				t.Fatal(err)
			}
			alice.env["GITHUB_TOKEN"] = ""
			alice.env["GITHUB_ACTOR"] = ""
			alice.run("init")
			alice.setVariable("DATABASE_URL", "first")
			assertSecret(t, alice, "first")
			alice.setVariable("DATABASE_URL", "second")
			alice.run("history", "diff", "1", "2")
			alice.run("history", "restore", "1")
			assertSecret(t, alice, "first")
			bob := newHarness(t, binary, "keyring")
			bob.env["GITHUB_TOKEN"] = ""
			bob.env["GITHUB_ACTOR"] = ""
			// Bob receives alice's enbu.toml, which now carries the trusted genesis.
			shared, err := config.LoadProjectFrom(alice.dir)
			if err != nil {
				t.Fatal(err)
			}
			if err := config.SaveProjectTo(bob.dir, shared); err != nil {
				t.Fatal(err)
			}
			bob.workspaceID = cfg.WorkspaceID
			joined := bob.run("init")
			if joined["pending"] != true {
				t.Fatalf("joining member: %+v", joined)
			}
			bob.fails("pull")
			alice.run("member", "approve", "--device", joined["device_id"].(string))
			assertSecret(t, bob, "first")
			bob.save()
			bob.unsetVariable("DATABASE_URL")
			alice.run("pull", "--yes")
			if file, err := os.ReadFile(filepath.Join(alice.dir, ".env")); err != nil || strings.Contains(string(file), "DATABASE_URL") {
				t.Fatalf("delete: %q %v", file, err)
			}
			// Moving a workspace retains its device Identity because its UUID is stable.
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
	if err := os.Remove(filepath.Join(h.dir, config.FileName)); err != nil {
		t.Fatal(err)
	}
	h.env["GITHUB_TOKEN"], h.env["GITHUB_ACTOR"] = "", ""
	repo := "e2e/" + h.workspaceID
	loc := h.run("artifact", "init", h.storageURL)
	h.workspaceID = loc["workspace"].(string)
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
		if !strings.HasPrefix(tag, "a2-control-") && !strings.HasPrefix(tag, "a2-commit-") {
			t.Fatal("tagged a dependency", tag)
		}
	}
}
