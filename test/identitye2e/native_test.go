//go:build identitye2e && (linux || windows)

package identitye2e

import (
	"bytes"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/identity"
)

// This opt-in test builds the production CLI without identitytest. It uses the
// host TPM through /dev/tpmrm0 or Windows TBS and a local OCI fixture.
// No persistent TPM handles or real repository data are used.
func TestNativeTPMCLI(t *testing.T) { //nolint:paralleltest // uses the real keyring and TPM of this machine
	if os.Getenv("ENBU_TEST_NATIVE_IDENTITY") != "1" {
		t.Skip("set ENBU_TEST_NATIVE_IDENTITY=1 with access to a real TPM 2.0")
	}
	registry := httptest.NewServer(newRegistry())
	defer registry.Close()
	host := "localhost:" + strings.Split(registry.Listener.Addr().String(), ":")[1]
	h := newHarness(t, buildCLI(t, host, false), "hardware")

	d := h.run("doctor")
	if d["backend"] != "tpm" || d["available"] != true || d["device"] == "test-only vTPM" {
		t.Fatalf("native TPM unavailable: %+v", d)
	}
	t.Logf("native TPM available: %v", d["device"])
	h.initialize()
	shown := h.run("identity", "show")
	recipient, ok := shown["recipient"].(string)
	if !ok || !strings.HasPrefix(recipient, "age1tagpq1") {
		t.Fatal("expected a hybrid TPM identity")
	}
	if shown["backend"] != "tpm" || shown["algorithm"] != "MLKEM768-P256" {
		t.Fatalf("init did not save a native TPM Identity: %+v", shown)
	}
	m := &identity.Manager{Dir: filepath.Join(h.env["XDG_DATA_HOME"], "enbu", "identities")}
	metadataPath := m.Path(h.workspaceID)
	saved, err := os.ReadFile(metadataPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Log("init: created and registered native TPM recipient")

	h.setVariable("DATABASE_URL", "first")
	assertSecret(t, h, "first")
	t.Log("add/pull: native TPM decryption succeeded in a new CLI process")
	id, commit := h.version()
	h.setVariable("DATABASE_URL", "second")

	// Verify that approval encrypts for both the hardware Identity and an ordinary
	// software recipient, and that both recover the actual saved secret value.
	peer := newHarness(t, h.binary, "keyring")
	peer.join(h)
	assertSecret(t, h, "second")
	assertSecret(t, peer, "second")

	h.restore(id, commit)
	assertSecret(t, h, "first")
	t.Log("history: decrypted previous snapshots and restored the original value")

	// Re-initialization must not replace an existing descriptor or identity.
	h.fails("init", h.storageURL)
	if shown := h.run("identity", "show"); shown["recipient"] != recipient {
		t.Fatalf("recipient changed after CLI restart: %+v", shown)
	}
	after, err := os.ReadFile(metadataPath)
	if err != nil || !bytes.Equal(saved, after) {
		t.Fatalf("saved TPM metadata changed across CLI processes: %v", err)
	}
	t.Log("restart: same recipient and TPM blobs reloaded; metadata unchanged")
}
