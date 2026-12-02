//go:build (linux || windows) && !identitytest

package auth

import (
	"os"
	"testing"

	"github.com/enbu-net/enbu/pkg/apperr"
)

func TestTPMNativeCredentialLifecycle(t *testing.T) { //nolint:paralleltest // replaces the credential store globals and sets environment variables
	if os.Getenv("ENBU_TEST_NATIVE_AUTH") != "1" {
		t.Skip("set ENBU_TEST_NATIVE_AUTH=1 on a TPM 2.0 device")
	}
	stubBackend(t)
	t.Setenv("ENBU_AUTH_BACKEND", "hardware")
	want := testAccount(1)
	if d := DiagnoseCredentials(); d.Backend != "tpm" || d.State != "available" {
		t.Fatalf("native TPM unavailable: %+v", d)
	}
	if err := saveToken(want); err != nil {
		t.Fatal(err)
	}
	if got, err := loadToken(); err != nil || *got != *want {
		t.Fatalf("could not reload the native TPM account: %v", err)
	}
	if err := deleteAccount(""); err != nil {
		t.Fatal(err)
	}
	if _, err := loadToken(); !apperr.Is(err, apperr.CodeNotAuthenticated) {
		t.Fatalf("load after deletion = %v", err)
	}
}
