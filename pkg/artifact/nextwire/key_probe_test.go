package nextwire

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/mldsa"
	"crypto/sha512"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/signing"
)

func TestPublicKeyCandidateInterpretation(t *testing.T) {
	t.Parallel()
	software, err := signing.NewSoftwareSigner(bytes.Repeat([]byte{1}, signing.SoftwareSeedSize))
	if err != nil {
		t.Fatal(err)
	}
	defer software.Close()
	p256, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), bytes.Repeat([]byte{2}, 32))
	if err != nil {
		t.Fatal(err)
	}
	classical, err := signing.NewP256Signer(p256)
	if err != nil {
		t.Fatal(err)
	}
	hardware, err := signing.NewCompositeSigner(bytes.Repeat([]byte{3}, signing.MLDSASeedSize), classical)
	if err != nil {
		_ = classical.Close()
		t.Fatal(err)
	}
	defer hardware.Close()
	first, err := age.GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	second, err := age.GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []signing.Signer{software, hardware} {
		pk := s.Public()
		card := &DeviceCard{
			Kind: deviceKind, Version: version,
			Key:       PublicKeyWire{Suite: signingSuite, Key: pk.Bytes},
			Recipient: first.PublicKey,
		}
		wire := encoded(t, card)
		got, id, err := DecodeDeviceCard(wire, limit)
		if err != nil || id != DeviceID(sha512.Sum384(wire)) {
			t.Fatal(id, err)
		}
		interpreted, err := candidatePublicKey(got)
		if err != nil || !interpreted.Equal(pk) {
			t.Fatal("candidate alg mapping mismatch", pk.Alg, err)
		}
		// The current implementation has a signing-key-only identity. The
		// draft card hash binds the age recipient too.
		got.Recipient = second.PublicKey
		changed := encoded(t, got)
		_, other, err := DecodeDeviceCard(changed, limit)
		if err != nil || other == id {
			t.Fatal("card identity did not bind its recipient", err)
		}
		got.Recipient = "not-a-recipient"
		if _, err := candidatePublicKey(got); err == nil {
			t.Fatal("accepted wrong recipient")
		}
	}
}

func TestPackBudgetIsNotCurrentProtocolBudget(t *testing.T) {
	t.Parallel()
	// The draft's material pack can contain a 4 MiB plaintext chunk, unlike
	// the old 1 MiB generic frame limit. This tests a caller-supplied budget
	// only; exact encrypted-wire bounds are still a protocol decision.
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

// candidatePublicKey explores the two currently implemented composite algorithms.
// The draft's one suite literal does not explicitly select either one.
// Length-based mapping here is a candidate interpretation, not a protocol
// resolution or general-purpose cryptographic negotiation.
func candidatePublicKey(card *DeviceCard) (signing.PublicKey, error) {
	if card == nil || card.Kind != deviceKind || card.Version != version || card.Key.Suite != signingSuite {
		return signing.PublicKey{}, artifact.ErrInvalid
	}
	var alg signing.Algorithm
	switch len(card.Key.Key) {
	case mldsa.MLDSA87PublicKeySize + ed25519.PublicKeySize:
		alg = signing.MLDSA87Ed25519
	case mldsa.MLDSA87PublicKeySize + 33:
		alg = signing.MLDSA87P256
	default:
		return signing.PublicKey{}, artifact.ErrInvalid
	}
	pk := signing.PublicKey{Alg: alg, Bytes: slices.Clone(card.Key.Key)}
	if err := pk.Validate(); err != nil {
		return signing.PublicKey{}, err
	}
	if _, err := age.ParseRecipient(card.Recipient); err != nil {
		return signing.PublicKey{}, err
	}
	return pk, nil
}
