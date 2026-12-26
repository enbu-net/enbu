package nextwire

import (
	"bytes"
	"encoding/hex"
	"os"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/signing"
)

const limit = 32 << 10

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func checkDigest(t *testing.T, digest []byte, want string) {
	t.Helper()
	if hex.EncodeToString(digest) != want {
		t.Fatalf("digest changed: got %x, want %s", digest, want)
	}
}

func encoded(t *testing.T, v any) []byte {
	t.Helper()
	wire, err := artifact.EncodeBounded(v, limit)
	if err != nil {
		t.Fatal(err)
	}
	return wire
}

func TestCommitFixture(t *testing.T) {
	t.Parallel()
	wire := fixture(t, "commit-envelope.cbor")
	body := fixture(t, "commit-body.cbor")
	got, err := DecodeCommit(wire, limit)
	if err != nil {
		t.Fatal(err)
	}
	c := &got.Commit
	bodyWire, statement, err := EncodeCommitBody(c.Workspace, c.Scope, c.Anchor, c.Author, c.Changes, limit)
	if err != nil || !bytes.Equal(bodyWire, body) || !bytes.Equal(got.Body, body) || statement != got.Ref.Statement {
		t.Fatal("canonical statement fixture did not round trip", err)
	}
	envelopeWire, ref, err := EncodeCommitEnvelope(bodyWire, got.Signature, limit)
	if err != nil || !bytes.Equal(envelopeWire, wire) || ref != got.Ref {
		t.Fatal("canonical envelope fixture did not round trip", err)
	}
	checkDigest(t, got.Ref.Statement[:], "57e3a2cf2bf6de07f769ddedfdb70e8f19f5d64cecb71736fc1c7e5d73ded8f2")
	checkDigest(t, got.Ref.Object[:], "24e273f83241bc91bbc2f61a876a85c6e5cc7928a98a8148e16ee66813d107db")
	if !bytes.Equal(got.Commit.Workspace[:], bytes.Repeat([]byte{0x11}, 16)) {
		t.Fatal("workspace mismatch")
	}
	other := got.Signature
	other.Value = []byte{1, 2}
	second, err := DecodeCommit(encoded(t, &signedRecord{Body: got.Body, Signatures: []Signature{other}}), limit)
	if err != nil || second.Ref.Statement != got.Ref.Statement || second.Ref.Object == got.Ref.Object {
		t.Fatal("statement and object IDs were not kept distinct", err)
	}
}

func TestCommitRejectsInvalidShape(t *testing.T) {
	t.Parallel()
	valid := fixture(t, "commit-envelope.cbor")
	parsed, err := DecodeCommit(valid, limit)
	if err != nil {
		t.Fatal(err)
	}
	sig := parsed.Signature
	commit := parsed.Commit
	badSigner := sig
	badSigner.Signer[0] ^= 1
	badKind := commit
	badKind.Kind = "enbu.anchor"
	badVersion := commit
	badVersion.Version++
	emptySignature := sig
	emptySignature.Value = []byte{}
	nonCanonicalInner := slices.Clone(parsed.Body)
	// The canonical uint version 1 follows the seven-field array and
	// "enbu.commit" tstr. 0x18 0x01 is the same value but not deterministic.
	const versionAt = 1 + 1 + len(commitKind)
	if nonCanonicalInner[versionAt] != 1 {
		t.Fatal("fixture version offset changed")
	}
	nonCanonicalInner = slices.Insert(nonCanonicalInner, versionAt, byte(0x18))
	// A digest bstr with the same field but 47 bytes.
	wrongLength := []any{commitKind, uint64(1), commit.Workspace, commit.Scope,
		commit.Anchor, bytes.Repeat([]byte{0x55}, 47), commit.Changes}
	cases := map[string][]byte{
		"trailing":           append(slices.Clone(valid), 0),
		"noncanonical outer": append([]byte{0x98, 0x02}, valid[1:]...),
		"noncanonical inner": encoded(t, &signedRecord{Body: nonCanonicalInner, Signatures: []Signature{sig}}),
		"wrong kind":         encoded(t, &signedRecord{Body: encoded(t, &badKind), Signatures: []Signature{sig}}),
		"wrong version":      encoded(t, &signedRecord{Body: encoded(t, &badVersion), Signatures: []Signature{sig}}),
		"wrong length":       encoded(t, &signedRecord{Body: encoded(t, wrongLength), Signatures: []Signature{sig}}),
		"no signer":          encoded(t, &signedRecord{Body: parsed.Body, Signatures: []Signature{}}),
		"two signers":        encoded(t, &signedRecord{Body: parsed.Body, Signatures: []Signature{sig, sig}}),
		"wrong signer":       encoded(t, &signedRecord{Body: parsed.Body, Signatures: []Signature{badSigner}}),
		"empty signature":    encoded(t, &signedRecord{Body: parsed.Body, Signatures: []Signature{emptySignature}}),
		"empty body":         encoded(t, &signedRecord{Body: []byte{}, Signatures: []Signature{sig}}),
	}
	for name, wire := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if _, err := DecodeCommit(wire, limit); err == nil {
				t.Fatal("accepted invalid shape")
			}
		})
	}
	if _, err := DecodeCommit(valid, len(valid)-1); err == nil {
		t.Fatal("accepted over caller's byte budget")
	}
}

func TestDeviceCardFixture(t *testing.T) {
	t.Parallel()
	wire := fixture(t, "device-card.cbor")
	card, id, err := DecodeDeviceCard(wire, limit)
	if err != nil {
		t.Fatal(card, err)
	}
	reencoded, again, err := EncodeDeviceCard(card.Key, card.Recipient, limit)
	if err != nil || !bytes.Equal(wire, reencoded) || again != id {
		t.Fatal("canonical card fixture did not round trip", err)
	}
	checkDigest(t, id[:], "78322914abd07c4c55cd7ffdf95b3e2a3e8900115a4d753ea37d3e6552322fc7")
	// The algorithm discriminator and key size are both validated.
	card.Key.Alg = signing.MLDSA87P256
	if _, _, err := DecodeDeviceCard(encoded(t, card), limit); err == nil {
		t.Fatal("accepted key bytes under the wrong algorithm")
	}
	card.Key.Alg = signing.MLDSA87Ed25519
	card.Recipient = "not-a-recipient"
	if _, _, err := DecodeDeviceCard(encoded(t, card), limit); err == nil {
		t.Fatal("accepted invalid recipient")
	}
}

func TestPackFixture(t *testing.T) {
	t.Parallel()
	wire := fixture(t, "pack.cbor")
	p, id, err := DecodePack(wire, limit)
	if err != nil || p.Content != Coverage || !bytes.Equal(p.Payload, []byte{0, 1}) {
		t.Fatal(p, err)
	}
	reencoded, again, err := EncodePack(p.Workspace, p.Scope, p.Content, p.Payload, limit)
	if err != nil || !bytes.Equal(reencoded, wire) || again != id {
		t.Fatal("canonical pack fixture did not round trip", err)
	}
	checkDigest(t, id[:], "97212eecd0746b7afae3a5c9aa92300b974fa603ee6994be4e30c7eb80305e88")
	p.Content = "unknown"
	if _, _, err := DecodePack(encoded(t, p), limit); err == nil {
		t.Fatal("accepted unknown pack kind")
	}
	p.Content = Coverage
	p.Payload = nil
	if _, _, err := DecodePack(encoded(t, p), limit); err == nil {
		t.Fatal("accepted null payload")
	}
}

func TestEncodeRejectsInvalidShape(t *testing.T) {
	t.Parallel()
	if _, _, err := EncodeDeviceCard(signing.PublicKey{}, "recipient", limit); err == nil {
		t.Fatal("encoded empty key")
	}
	if _, _, err := EncodeDeviceCard(signing.PublicKey{}, "", limit); err == nil {
		t.Fatal("encoded empty recipient")
	}
	if _, _, err := EncodePack(WorkspaceID{}, ScopeID{}, "unknown", []byte{}, limit); err == nil {
		t.Fatal("encoded unknown pack kind")
	}
	if _, _, err := EncodePack(WorkspaceID{}, ScopeID{}, Coverage, nil, limit); err == nil {
		t.Fatal("encoded null payload")
	}
	wire := fixture(t, "commit-envelope.cbor")
	got, err := DecodeCommit(wire, limit)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := EncodeCommitEnvelope(got.Body, got.Signature, len(wire)-1); err == nil {
		t.Fatal("encoded over limit")
	}
	got.Signature.Signer[0] ^= 1
	if _, _, err := EncodeCommitEnvelope(got.Body, got.Signature, limit); err == nil {
		t.Fatal("encoded mismatched author")
	}
}
