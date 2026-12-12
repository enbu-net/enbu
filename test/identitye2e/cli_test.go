//go:build identitye2e

package identitye2e

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/dotenv"
	"github.com/enbu-net/enbu/pkg/identity"
	"github.com/zalando/go-keyring"
)

type cliHarness struct {
	t                                   *testing.T
	binary, dir                         string
	env                                 map[string]string
	workspaceID, storageURL, repository string
}

func (h *cliHarness) process(args ...string) ([]byte, []byte, error) {
	h.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, h.binary, args...)
	cmd.Dir = h.dir
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		if _, overridden := h.env[name]; !overridden {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	for name, value := range h.env {
		cmd.Env = append(cmd.Env, name+"="+value)
	}
	if os.Getenv("ENBU_TEST_COVERAGE_DIR") != "" {
		cmd.Env = append(cmd.Env, "ENBU_TEST_COVERAGE_NAME="+h.t.Name())
	}
	var out, stderr bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &stderr
	err := cmd.Run()
	return out.Bytes(), stderr.Bytes(), err
}

func (h *cliHarness) run(args ...string) map[string]any {
	h.t.Helper()
	args = append(args, "--json")
	out, stderr, err := h.process(args...)
	if err != nil {
		h.t.Fatalf("CLI %v: %v\nstdout: %s\nstderr: %s", args, err, out, stderr)
	}
	if len(stderr) != 0 {
		h.t.Fatalf("JSON CLI wrote stderr: %s", stderr)
	}
	var envelope map[string]any
	if err := json.Unmarshal(out, &envelope); err != nil {
		h.t.Fatalf("invalid JSON: %s %v", out, err)
	}
	if envelope["ok"] != true {
		h.t.Fatalf("unsuccessful envelope: %s", out)
	}
	data, ok := envelope["data"].(map[string]any)
	if !ok {
		h.t.Fatalf("unexpected data: %s", out)
	}
	return data
}

func (h *cliHarness) fails(args ...string) {
	h.t.Helper()
	out, _, err := h.process(append(args, "--json")...)
	if err == nil {
		h.t.Fatalf("CLI succeeded unexpectedly: %v", args)
	}
	var envelope map[string]any
	if err := json.Unmarshal(out, &envelope); err != nil || envelope["ok"] != false {
		h.t.Fatalf("missing JSON error: %s %v", out, err)
	}
}

func newHarness(t *testing.T, binary, backend string) *cliHarness {
	t.Helper()
	return newHarnessIn(t, binary, backend, t.TempDir())
}

func newHarnessIn(t *testing.T, binary, backend, dir string) *cliHarness {
	t.Helper()
	var suffix [16]byte
	rand.Read(suffix[:])
	repo := "e2e/" + hex.EncodeToString(suffix[:])
	h := &cliHarness{t: t, binary: binary, dir: dir, repository: repo, storageURL: "oci://" + binaryHosts[binary] + "/" + repo + "?plain_http=true", env: map[string]string{
		"XDG_DATA_HOME": filepath.Join(dir, "data"), "ENBU_IDENTITY_BACKEND": backend, "ENBU_TEST_TPM_URL": "",
		"GITHUB_TOKEN": "", "GITHUB_ACTOR": "", "NO_COLOR": "1",
	}}
	t.Cleanup(func() {
		if h.workspaceID == "" {
			return
		}
		m := &identity.Manager{Dir: filepath.Join(h.env["XDG_DATA_HOME"], "enbu", "identities")}
		b, err := os.ReadFile(m.Path(h.workspaceID))
		if err != nil {
			return
		}
		var md identity.Metadata
		if json.Unmarshal(b, &md) == nil && md.Backend == "keyring" {
			_ = keyring.Delete("enbu-identity-v1", md.Reference)
		}
	})
	return h
}

var binaryHosts = map[string]string{}

func buildCLI(t *testing.T, host string, testTransport bool) string {
	t.Helper()
	name := "enbu"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	binary := filepath.Join(t.TempDir(), name)
	args := []string{"build", "-buildvcs=false", "-ldflags", "-X main.Version=identity-e2e", "-o", binary}
	// The shared CLI lifecycle runs against local:// too, which only fixture builds accept.
	tags := []string{"fixture"}
	if testTransport {
		tags = append(tags, "identitytest")
	}
	if os.Getenv("ENBU_TEST_COVERAGE_DIR") != "" {
		tags = append(tags, "enbucoverage")
	}
	args = append(args, "-tags="+strings.Join(tags, ","), ".")
	cmd := exec.Command("go", args...)
	cmd.Dir = filepath.Join("..", "..")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build CLI: %s %v", out, err)
	}
	binaryHosts[binary] = host
	return binary
}

func TestIdentityCLI(t *testing.T) { //nolint:paralleltest // uses the real keyring and TPM of this machine
	registry := httptest.NewServer(newRegistry())
	defer registry.Close()
	host := "localhost:" + strings.Split(registry.Listener.Addr().String(), ":")[1]
	binary := buildCLI(t, host, true)
	t.Run("TPMLifecycleRestartMixedAndCorruption", func(t *testing.T) {
		h := newHarness(t, binary, "hardware")
		state := filepath.Join(t.TempDir(), "vtpm.json")
		endpoint, stop := startVTPM(t, state)
		h.env["ENBU_TEST_TPM_URL"] = endpoint
		h.initialize()
		created := h.run("identity", "show")
		if created["backend"] != "tpm" || created["algorithm"] != "MLKEM768-P256" {
			t.Fatalf("%+v", created)
		}
		recipient := created["recipient"].(string)
		if !strings.HasPrefix(recipient, "age1tagpq1") {
			t.Fatal(recipient)
		}
		if d := h.run("doctor"); d["available"] != true {
			t.Fatalf("doctor: %+v", d)
		}
		h.fails("init", h.storageURL)
		h.setVariable("DATABASE_URL", "first")
		assertSecret(t, h, "first")
		id, commit := h.version()
		h.setVariable("DATABASE_URL", "second")
		peer := newHarness(t, binary, "keyring")
		peer.join(h)
		assertSecret(t, peer, "second")
		stop()
		endpoint, _ = startVTPM(t, state)
		h.env["ENBU_TEST_TPM_URL"] = endpoint
		if shown := h.run("identity", "show"); shown["recipient"] != recipient {
			t.Fatal("recipient changed after restart")
		}
		assertSecret(t, h, "second")
		h.restore(id, commit)
		assertSecret(t, h, "first")
		// Missing TPM and corrupt blobs must not replace a saved identity.
		m := &identity.Manager{Dir: filepath.Join(h.env["XDG_DATA_HOME"], "enbu", "identities")}
		path := m.Path(h.workspaceID)
		saved, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		h.env["ENBU_TEST_TPM_URL"] = "http://127.0.0.1:1"
		h.env["ENBU_IDENTITY_BACKEND"] = "auto"
		h.fails("identity", "create")
		if after, _ := os.ReadFile(path); !bytes.Equal(saved, after) {
			t.Fatal("replaced saved identity without hardware")
		}
		h.env["ENBU_TEST_TPM_URL"] = endpoint
		var md identity.Metadata
		if err := json.Unmarshal(saved, &md); err != nil {
			t.Fatal(err)
		}
		md.TPM.ECDH.Private[len(md.TPM.ECDH.Private)-1] ^= 1
		b, _ := json.Marshal(md)
		if err := os.WriteFile(path, b, 0o600); err != nil {
			t.Fatal(err)
		}
		h.fails("pull")
		h.fails("identity", "create")
		if after, _ := os.ReadFile(path); !bytes.Equal(b, after) {
			t.Fatal("replaced corrupt identity")
		}
	})
	t.Run("OSKeyringFallbackAndReload", func(t *testing.T) {
		h := newHarness(t, binary, "auto")
		h.env["ENBU_TEST_TPM_URL"] = "http://127.0.0.1:1"
		h.initialize()
		created := h.run("identity", "show") // Mandatory real keyring, no mocks.
		if created["backend"] != "keyring" || created["algorithm"] != "MLKEM768-X25519" {
			t.Fatalf("fallback: %+v", created)
		}
		recipient := created["recipient"].(string)
		if shown := h.run("identity", "show"); shown["recipient"] != recipient {
			t.Fatal("keyring reload changed recipient")
		}
		if again := h.run("identity", "create"); again["recipient"] != recipient {
			t.Fatal("keyring creation did not reuse")
		}
		m := &identity.Manager{Dir: filepath.Join(h.env["XDG_DATA_HOME"], "enbu", "identities")}
		b, err := os.ReadFile(m.Path(h.workspaceID))
		if err != nil {
			t.Fatal(err)
		}
		var md identity.Metadata
		if err := json.Unmarshal(b, &md); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = keyring.Delete("enbu-identity-v1", md.Reference) })
		h.setVariable("DATABASE_URL", "first")
		assertSecret(t, h, "first")
		h.env["ENBU_IDENTITY_BACKEND"] = "hardware"
		h.fails("identity", "show")
		h.env["ENBU_IDENTITY_BACKEND"] = "keyring"
		if err := keyring.Set("enbu-identity-v1", md.Reference, "corrupt"); err != nil {
			t.Fatal(err)
		}
		h.fails("pull")
		h.fails("identity", "create")
	})
	// The binary, the repository, the data directory and the files a command
	// names all have Japanese and spaces in their paths, as under a home folder
	// such as C:\Users\山田 太郎. This runs on Windows, macOS and Linux with the
	// real OS keyring.
	t.Run("NonASCIIPaths", func(t *testing.T) {
		base := filepath.Join(t.TempDir(), "日本語 フォルダ (テスト)")
		installed := filepath.Join(base, "インストール 先", filepath.Base(binary))
		if err := os.MkdirAll(filepath.Dir(installed), 0o700); err != nil {
			t.Fatal(err)
		}
		exe, err := os.ReadFile(binary)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(installed, exe, 0o700); err != nil {
			t.Fatal(err)
		}
		binaryHosts[installed] = binaryHosts[binary]
		repo := filepath.Join(base, "マイ リポジトリ")
		if err := os.MkdirAll(filepath.Join(repo, "サブ フォルダ"), 0o700); err != nil {
			t.Fatal(err)
		}
		const output = ".env"
		h := newHarnessIn(t, installed, "keyring", repo)
		h.env["XDG_DATA_HOME"] = filepath.Join(base, "データ 置き場")
		h.initialize()
		created := h.run("identity", "show")
		if created["backend"] != "keyring" {
			t.Fatalf("identity: %+v", created)
		}
		h.setVariable("DATABASE_URL", "postgres://ユーザー:パス@ホスト/データベース")
		h.setVariable("GREETING", "こんにちは 世界")
		// A file named in Japanese, in UTF-16 as Windows PowerShell 5.1 writes
		// it, kept as the bytes it is.
		units := utf16.Encode([]rune("\uFEFF設定=値\r\n"))
		file := make([]byte, 0, 2*len(units))
		for _, u := range units {
			file = append(file, byte(u), byte(u>>8))
		}
		named := filepath.Join(repo, "サブ フォルダ", "秘密 ファイル.txt")
		if err := os.WriteFile(named, file, 0o600); err != nil {
			t.Fatal(err)
		}
		h.run("add", named)
		h.run("push")
		// A subfolder finds the workspace descriptor above it.
		h.dir = filepath.Join(repo, "サブ フォルダ")
		assertSecret(t, h, "postgres://ユーザー:パス@ホスト/データベース")
		h.dir = repo
		// Both files come back from the environment.
		for _, p := range []string{filepath.Join(repo, output), named} {
			if err := os.Remove(p); err != nil {
				t.Fatal(err)
			}
		}
		if out, stderr, err := h.process("pull", "--yes"); err != nil {
			t.Fatalf("pull: %v\n%s\n%s", err, out, stderr)
		}
		got, err := os.ReadFile(filepath.Join(repo, output))
		if err != nil || !strings.Contains(string(got), `GREETING="こんにちは 世界"`) {
			t.Fatalf("%s = %q, %v", output, got, err)
		}
		if saved, err := os.ReadFile(named); err != nil || !bytes.Equal(saved, file) {
			t.Fatalf("%s = %q, %v", named, saved, err)
		}
	})
	t.Run("ProductionBuildExcludesSoftwareTransport", func(t *testing.T) {
		production := buildCLI(t, host, false)
		h := newHarness(t, production, "hardware")
		endpoint, _ := startVTPM(t, filepath.Join(t.TempDir(), "state.json"))
		h.env["ENBU_TEST_TPM_URL"] = endpoint
		d := h.run("doctor")
		if d["device"] == "test-only vTPM" {
			t.Fatal("production build contains test transport")
		}
	})
}

// setVariable sets key in the .env of the folder and sends it, as a person
// editing .env and running push does.
func (h *cliHarness) setVariable(key, value string) {
	h.t.Helper()
	h.editEnv(func(doc *dotenv.Document) error { return doc.Set(key, value) })
}

// unsetVariable removes key from the .env of the folder and sends it.
func (h *cliHarness) unsetVariable(key string) {
	h.t.Helper()
	h.editEnv(func(doc *dotenv.Document) error {
		doc.Unset(key)
		return nil
	})
}

func (h *cliHarness) editEnv(edit func(*dotenv.Document) error) {
	h.t.Helper()
	path := filepath.Join(h.dir, ".env")
	data, err := os.ReadFile(path)
	exists := err == nil
	if err != nil && !os.IsNotExist(err) {
		h.t.Fatal(err)
	}
	doc, err := dotenv.ParseDocument(data)
	if err != nil {
		h.t.Fatal(err)
	}
	if err := edit(doc); err != nil {
		h.t.Fatal(err)
	}
	if err := os.WriteFile(path, doc.Bytes(), 0o600); err != nil {
		h.t.Fatal(err)
	}
	if !exists {
		h.run("add", ".env", "--merge-mode", "dotenv")
	}
	h.run("push")
}

// assertSecret pulls and checks DATABASE_URL in the .env pull saved at the
// workspace root, including when invoked from a subfolder.
func assertSecret(t *testing.T, h *cliHarness, want string) {
	t.Helper()
	root, err := config.FindProject(h.dir)
	if err != nil {
		t.Fatal(err)
	}
	// Only a value the pull itself saved counts, not a copy left from before.
	if err := os.Remove(filepath.Join(root, ".env")); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	data := h.run("pull", "--yes")
	if strings.Contains(fmt.Sprint(data), want) {
		t.Fatalf("pull --json printed a value: %+v", data)
	}
	file, err := os.ReadFile(filepath.Join(root, ".env"))
	if err != nil {
		t.Fatal(err)
	}
	vars, err := dotenv.Parse(file)
	if err != nil || vars["DATABASE_URL"] != want {
		t.Fatalf("pull saved DATABASE_URL=%q (%v), want %s", vars["DATABASE_URL"], err, want)
	}
}
