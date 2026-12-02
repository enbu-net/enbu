//go:build (linux || windows) && !identitytest

package auth

import (
	"os"
	"testing"

	"github.com/enbu-net/enbu/pkg/apperr"
)

func TestTPMNativeCredentialLifecycle(t *testing.T) { //nolint:paralleltest // uses the TPM of this machine
	if os.Getenv("ENBU_TEST_NATIVE_AUTH") != "1" {
		t.Skip("set ENBU_TEST_NATIVE_AUTH=1 on a TPM 2.0 device")
	}
	f := stubBackend(t)
	f.store.Mode = "hardware"
	want := testAccount(1)
	if d := f.store.Diagnose(); d.Backend != "tpm" || d.State != "available" {
		t.Fatalf("native TPM unavailable: %+v", d)
	}
	if err := f.saveToken(want); err != nil {
		t.Fatal(err)
	}
	if got, err := f.loadToken(); err != nil || *got != *want {
		t.Fatalf("could not reload the native TPM account: %v", err)
	}
	if err := f.deleteAccount(""); err != nil {
		t.Fatal(err)
	}
	if _, err := f.loadToken(); !apperr.Is(err, apperr.CodeNotAuthenticated) {
		t.Fatalf("load after deletion = %v", err)
	}
}
