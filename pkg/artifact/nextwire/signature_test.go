package nextwire

import (
	"bytes"
	"crypto/mldsa"
	"crypto/sha512"
	"testing"

	"github.com/enbu-net/enbu/pkg/signing"
)

const componentDomain = "enbu.composite-signature.v1"

func TestTaggedSigningTranscript(t *testing.T) {
	t.Parallel()
	body := fixture(t, "commit-body.cbor")
	c, err := decodeCommitBody(body, limit)
	if err != nil {
		t.Fatal(err)
	}
	tagged, err := signatureBody(CommitStatement, body, c.Author, limit)
	if err != nil {
		t.Fatal(err)
	}
	direct := directArray(directText("enbu.commit"), directBstr(body))
	if !bytes.Equal(tagged, direct) {
		t.Fatal("tagged CBOR differed from independent encoder")
	}
	taggedHash := sha512.Sum384(tagged)
	checkDigest(t, taggedHash[:], "1435113f0b8d54879a8a0fdb08e65ffd56b7e5780b26bc8f89bbac93a653f7fa0ebe3d9c07d15fdad5de9b51f1a04cb6")
	message := signing.Message(signatureDomain, tagged)
	messageHash := sha512.Sum384(message)
	checkDigest(t, messageHash[:], "d1cf23da883ef9ae4e93b5f214b24436f002638e7969051b47515fbf271b291f8c2c06f03eb12450dce049c1aa9b54d4")
	// The tagged tuple independently delimits its fields.
	a := encoded(t, &taggedStatement{Kind: "a", Body: []byte("bc")})
	b := encoded(t, &taggedStatement{Kind: "ab", Body: []byte("c")})
	if bytes.Equal(a, b) {
		t.Fatal("tuple boundary not bound")
	}
	for _, f := range signerFixtures(t) {
		pk := f.signer.Public()
		sig, err := f.signer.Sign(signatureDomain, tagged)
		if err != nil {
			t.Fatal(err)
		}
		checkCompositeTranscript(t, pk, message, sig)
	}
}

func checkCompositeTranscript(t *testing.T, pk signing.PublicKey, message, sig []byte) {
	t.Helper()
	// Independently reconstruct the existing Signer composite wrapper and
	// verify the two actual component signatures over those exact bytes.
	inner := append([]byte(pk.Alg), 0)
	inner = append(inner, message...)
	wrapped := append([]byte(componentDomain), 0)
	wrapped = append(wrapped, inner...)
	wrappedHash := sha512.Sum384(wrapped)
	var suffix signing.Algorithm
	switch pk.Alg {
	case signing.MLDSA87Ed25519:
		suffix = signing.Ed25519
		checkDigest(t, wrappedHash[:], "2d639ea14dfb6366b09f04d1daddd87056152e8ef4cfe48cb322548a1a255212544a3134b65a54f172f6156167f3128e")
	case signing.MLDSA87P256:
		suffix = signing.P256
		checkDigest(t, wrappedHash[:], "4b61d374a5104937ad6ea2a0d3ef6140f42d181e8ecc3eb185c94bd47677b402d5801cc513bc5662b5c9a6e6d4c8cf63")
	default:
		t.Fatal("unexpected algorithm")
	}
	pq, err := mldsa.NewPublicKey(mldsa.MLDSA87(), pk.Bytes[:mldsa.MLDSA87PublicKeySize])
	if err != nil {
		t.Fatal(err)
	}
	if err := mldsa.Verify(pq, wrapped, sig[:mldsa.MLDSA87SignatureSize], &mldsa.Options{Context: "enbu"}); err != nil {
		t.Fatal("PQ wrapper mismatch", err)
	}
	classical := signing.PublicKey{Alg: suffix, Bytes: pk.Bytes[mldsa.MLDSA87PublicKeySize:]}
	if err := signing.VerifyComponent(classical, componentDomain, inner, sig[mldsa.MLDSA87SignatureSize:]); err != nil {
		t.Fatal("classical wrapper mismatch", err)
	}
}

func TestSingleStatementSignature(t *testing.T) {
	t.Parallel()
	fs := signerFixtures(t)
	for i, f := range fs {
		body, _, err := EncodeCommitBody(WorkspaceID{1}, ScopeID{2}, RecordRef{}, f.id, ObjectID{3}, limit)
		if err != nil {
			t.Fatal(err)
		}
		sig, err := SignStatement(CommitStatement, body, f.card, f.signer, limit)
		if err != nil || sig.Signer != f.id {
			t.Fatal("SignStatement", err)
		}
		wire, _, err := EncodeCommitEnvelope(body, sig, limit)
		if err != nil {
			t.Fatal(err)
		}
		decoded, err := DecodeCommit(wire, limit)
		if err != nil {
			t.Fatal(err)
		}
		if err := VerifyStatementSignature(CommitStatement, decoded.Body, decoded.Signature, f.card, limit); err != nil {
			t.Fatal("cryptographic check", err)
		}
		if err := VerifyStatementSignature(CommitStatement, body, sig, fs[1-i].card, limit); err == nil {
			t.Fatal("wrong device card")
		}
		if err := VerifyStatementSignature(AnchorStatement, body, sig, f.card, limit); err == nil {
			t.Fatal("wrong statement kind")
		}
		if _, err := SignStatement(CommitStatement, body, f.card, fs[1-i].signer, limit); err == nil {
			t.Fatal("wrong signing key for device card")
		}
		changed, _, err := EncodeCommitBody(WorkspaceID{1}, ScopeID{2}, RecordRef{}, f.id, ObjectID{4}, limit)
		if err != nil {
			t.Fatal(err)
		}
		if err := VerifyStatementSignature(CommitStatement, changed, sig, f.card, limit); err == nil {
			t.Fatal("wrong statement contents")
		}
		otherAuthor, _, err := EncodeCommitBody(WorkspaceID{1}, ScopeID{2}, RecordRef{}, fs[1-i].id, ObjectID{3}, limit)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := SignStatement(CommitStatement, otherAuthor, f.card, f.signer, limit); err == nil {
			t.Fatal("wrong stated Commit author")
		}
	}
}

func TestOtherStructuralStatementsCanCarryIndividualSignatures(t *testing.T) {
	t.Parallel()
	f := signerFixtures(t)[0]
	for kind, name := range map[StatementKind]string{
		RootStatement:   "root-body.cbor",
		GrantStatement:  "grant-body.cbor",
		AnchorStatement: "anchor-body.cbor",
	} {
		body := fixture(t, name)
		sig, err := SignStatement(kind, body, f.card, f.signer, limit)
		if err != nil {
			t.Fatal(kind, err)
		}
		if err := VerifyStatementSignature(kind, body, sig, f.card, limit); err != nil {
			t.Fatal(kind, err)
		}
		// These are only individual signatures, not Root threshold or
		// Grant/Anchor acceptance and not proof of authority.
	}
	if _, err := SignStatement(StatementKind("enbu.join-request"), fixture(t, "commit-body.cbor"), f.card, f.signer, limit); err == nil {
		t.Fatal("unsupported statement accepted")
	}
}
