package apptest

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"io/fs"
	"testing"

	agecrypto "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/signing"
)

func TestIdentitiesCreateOnceThenReuse(t *testing.T) {
	t.Parallel()
	var s Identities
	if _, err := s.Load(context.Background(), "ws"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("load before create: %v", err)
	}
	if _, err := s.Info(context.Background(), "ws"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("info before create: %v", err)
	}
	first, info, _, err := s.Create(context.Background(), "ws")
	if err != nil {
		t.Fatal(err)
	}
	if !info.Created || info.DeviceID != string(first.Signer.Public().DeviceID()) || info.Recipient != first.Identity.Recipient().String() {
		t.Fatalf("first create: %+v", info)
	}
	_, again, _, err := s.Create(context.Background(), "ws")
	if err != nil {
		t.Fatal(err)
	}
	if again.Created || again.DeviceID != info.DeviceID || again.Recipient != info.Recipient {
		t.Fatalf("second create must reuse the keys: %+v", again)
	}
	_, other, _, _ := s.Create(context.Background(), "other")
	if other.DeviceID == info.DeviceID || other.Recipient == info.Recipient {
		t.Fatal("two workspaces share keys")
	}
}

func TestIdentitiesUseInstallsKnownKeys(t *testing.T) {
	t.Parallel()
	_, sign, _ := ed25519.GenerateKey(rand.Reader)
	age, _ := agecrypto.GenerateHybridIdentity()
	var s Identities
	s.Use("ws", age, sign)
	d, err := s.Load(context.Background(), "ws")
	if err != nil {
		t.Fatal(err)
	}
	if d.Signer.Public().DeviceID() != mustSoftwareSigner(t, sign).Public().DeviceID() || d.Identity.Recipient().String() != age.Recipient().String() {
		t.Fatal("Use did not install the given keys")
	}
	shared := Identities{Age: age}
	d, _, _, _ = shared.Create(context.Background(), "any")
	if d.Identity.Recipient().String() != age.Recipient().String() {
		t.Fatal("Age is not used for new workspaces")
	}
}

func mustSoftwareSigner(t *testing.T, sign ed25519.PrivateKey) signing.Signer {
	t.Helper()
	s, err := softwareSigner(sign)
	if err != nil {
		t.Fatal(err)
	}
	return s
}
