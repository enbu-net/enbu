package nextwire

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha512"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/signing"
)

type signerFixture struct {
	signer signing.Signer
	card   *DeviceCard
	id     DeviceID
}

func signerFixtures(t *testing.T) []signerFixture {
	t.Helper()
	software, err := signing.NewSoftwareSigner(bytes.Repeat([]byte{1}, signing.SoftwareSeedSize))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = software.Close() })
	key, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), bytes.Repeat([]byte{2}, 32))
	if err != nil {
		t.Fatal(err)
	}
	classical, err := signing.NewP256Signer(key)
	if err != nil {
		t.Fatal(err)
	}
	composite, err := signing.NewCompositeSigner(bytes.Repeat([]byte{3}, signing.MLDSASeedSize), classical)
	if err != nil {
		_ = classical.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = composite.Close() })
	var fixtures []signerFixture
	for i, s := range []signing.Signer{software, composite} {
		name := []string{"ed25519", "p256"}[i]
		pk := s.Public()
		// Public-only vectors freeze the canonical representation. Their
		// signing keys are derived from explicit, test-only seeds.
		if !bytes.Equal(pk.Bytes, fixture(t, "key-"+name+".bin")) {
			t.Fatal("public signing key fixture changed", name)
		}
		recipient := string(fixture(t, "recipient-"+name+".txt"))
		wire, id, err := EncodeDeviceCard(pk, recipient, limit)
		if err != nil || !bytes.Equal(wire, directCard(t, name)) {
			t.Fatal("canonical card mismatch", name, err)
		}
		card, got, err := DecodeDeviceCard(wire, limit)
		if err != nil || got != id || !card.Key.Equal(pk) {
			t.Fatal("typed public key did not round trip", name, err)
		}
		fixtures = append(fixtures, signerFixture{signer: s, card: card, id: id})
	}
	return fixtures
}

func TestExistingPublicKeyWire(t *testing.T) {
	t.Parallel()
	for _, f := range signerFixtures(t) {
		key := f.signer.Public()
		direct := append([]byte{0xa2}, directText("alg")...)
		direct = append(direct, directText(string(key.Alg))...)
		direct = append(direct, directText("key")...)
		direct = append(direct, directBstr(key.Bytes)...)
		if !bytes.Equal(encoded(t, &key), direct) {
			t.Fatal("canonical PublicKey map differed")
		}
		t.Logf("%s: public key map %d bytes", key.Alg, len(direct))
	}
}

func TestRootDistinctNormalizedSigningKeys(t *testing.T) {
	t.Parallel()
	fixtures := signerFixtures(t)
	first, second := fixtures[0].card, fixtures[1].card
	valid := &Root{Threshold: 2, Signers: []RootSigner{{Card: *first}, {Card: *second}}, Grants: []RecordRef{}}
	wire, _, err := EncodeRootBody(valid, limit)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := DecodeRootBody(wire, limit); err != nil {
		t.Fatal("distinct valid keys rejected", err)
	}

	sameKey := *first
	sameKey.Recipient = second.Recipient
	_, sameID, err := cardWire(&sameKey, limit)
	if err != nil || sameID == fixtures[0].id || sameKey.Key.DeviceID() != first.Key.DeviceID() {
		t.Fatal("card and normalized signing identity mismatch", err)
	}
	for _, recovery := range []bool{false, true} {
		threshold := uint64(2)
		if recovery {
			threshold = 1
		}
		duplicate := &Root{Threshold: threshold, Signers: []RootSigner{{Card: *first}, {Card: sameKey, Recovery: recovery}}, Grants: []RecordRef{}}
		if _, _, err := EncodeRootBody(duplicate, limit); err == nil {
			t.Fatal("duplicate normalized signing key encoded")
		}
		var raw rootWire
		if err := artifact.DecodeBounded(wire, &raw, limit); err != nil {
			t.Fatal(err)
		}
		raw.Threshold = threshold
		signer, err := encodeRootSigner(&duplicate.Signers[1], limit)
		if err != nil {
			t.Fatal(err)
		}
		raw.Signers[1] = signer
		if _, _, err := DecodeRootBody(encoded(t, &raw), limit); err == nil {
			t.Fatal("duplicate normalized signing key decoded")
		}
	}
}

func TestPackBudgetIsNotCurrentProtocolBudget(t *testing.T) {
	t.Parallel()
	wire, _, err := EncodePack(WorkspaceID{}, ScopeID{}, Material, make([]byte, 4<<20), (4<<20)+1024)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := DecodePack(wire, 1<<20); err == nil {
		t.Fatal("old byte budget accepted large material pack")
	}
	if got, _, err := DecodePack(wire, (4<<20)+1024); err != nil || len(got.Payload) != 4<<20 {
		t.Fatal(err)
	}
}

// The full card identity is distinct from the existing signing-key identity.
func TestDeviceCardHashIncludesRecipient(t *testing.T) {
	t.Parallel()
	fs := signerFixtures(t)
	first, other := *fs[0].card, *fs[1].card
	first.Recipient = other.Recipient
	wire, id, err := cardWire(&first, limit)
	if err != nil || id == fs[0].id || id != DeviceID(sha512.Sum384(wire)) || !first.Key.Equal(fs[0].card.Key) {
		t.Fatal("wrong card identity", err)
	}
}
