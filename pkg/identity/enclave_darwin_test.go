//go:build darwin

package identity

import (
	"context"
	"os"
	"testing"
)

func TestSecureEnclaveConstantsLoadWithTheFrameworks(t *testing.T) {
	t.Parallel()
	a, err := loadSecurity()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range frameworkConstants {
		if a.constant(name) == 0 {
			t.Errorf("%s is zero", name)
		}
	}
	if a.keyCallbacks == 0 || a.valueCallbacks == 0 {
		t.Error("dictionary callbacks are missing")
	}
}

func TestSecureEnclaveRefusesMetadataWithoutKeyData(t *testing.T) {
	t.Parallel()
	b := &enclaveBackend{}
	if _, _, err := b.Load(&Metadata{Backend: "secure-enclave", Algorithm: algHardware}); err == nil {
		t.Fatal("loaded metadata without key data")
	}
}

func TestSecureEnclaveNativeLifecycle(t *testing.T) {
	t.Parallel()
	if os.Getenv("ENBU_TEST_NATIVE_IDENTITY") != "1" {
		t.Skip("set ENBU_TEST_NATIVE_IDENTITY=1 on a Secure Enclave device")
	}
	b := &enclaveBackend{}
	if d := b.Probe(); !d.Available {
		t.Fatalf("native hardware unavailable: %+v", d)
	}
	m := &Manager{Dir: t.TempDir(), Mode: "hardware", Hardware: b}
	d, info, _, err := m.Create(context.Background(), "o/r")
	if err != nil {
		t.Fatal(err)
	}
	_ = d.Close()
	loaded, err := m.Load(context.Background(), "o/r")
	if err != nil {
		t.Fatal(err)
	}
	roundTrip(t, loaded, info.Recipient)
	_ = loaded.Close()

	// A restore that yields another key must be refused, never used.
	md, err := m.read("o/r")
	if err != nil {
		t.Fatal(err)
	}
	other := &Metadata{}
	key, s, err := b.Create(other)
	if err != nil {
		t.Fatal(err)
	}
	_ = key.Close()
	_ = s.Close()
	swapped := *md
	swapped.Enclave = &EnclaveKeys{ECDH: other.Enclave.ECDH, ECDHPublic: md.Enclave.ECDHPublic, Sign: md.Enclave.Sign}
	if _, _, err := b.Load(&swapped); err == nil {
		t.Fatal("loaded another key's data under this public key")
	}
	// Changed key data is not tested here: a real Secure Enclave ignores
	// some of its bytes (so a change there still restores this key, which
	// the public-key check accepts) and was seen to block on others.
}
