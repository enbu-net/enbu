package nextwire

import (
	"bytes"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
)

func TestJoinRequestCanonicalTranscriptAndSigner(t *testing.T) {
	t.Parallel()
	fs := signerFixtures(t)
	for i, f := range fs {
		workspace, scope, nonce := WorkspaceID{1}, ScopeID{2}, artifact.ID{3}
		name := []byte{0x11, 0x22}
		body, id, err := EncodeJoinRequestBody(workspace, scope, f.card, name, nil, nonce, limit)
		if err != nil || id != f.id {
			t.Fatal(err)
		}
		direct := directArray(directText("enbu.join"), []byte{1}, directBstr(workspace[:]), directBstr(scope[:]), directCard(t, []string{"ed25519", "p256"}[i]), directBstr(name), []byte{0xf6}, directBstr(nonce[:]))
		if !bytes.Equal(body, direct) {
			t.Fatal("independent join body encoding differed")
		}
		transcript, err := signatureBody(JoinStatement, body, id, limit)
		if err != nil || !bytes.Equal(transcript, directArray(directText("enbu.join"), directBstr(direct))) {
			t.Fatal(err)
		}
		sig, err := SignStatement(JoinStatement, body, f.card, f.signer, limit)
		if err != nil {
			t.Fatal(err)
		}
		wire, ref, err := EncodeJoinRequestEnvelope(body, sig, limit)
		if err != nil {
			t.Fatal(err)
		}
		decoded, err := DecodeJoinRequest(wire, limit)
		if err != nil || decoded.Ref != ref || decoded.Device != id || decoded.Request.Nonce != nonce {
			t.Fatal(err)
		}
		if err := VerifyStatementSignature(JoinStatement, decoded.Body, decoded.Signature, &decoded.Request.Card, limit); err != nil {
			t.Fatal(err)
		}
		if err := VerifyStatementSignature(JoinStatement, body, sig, fs[1-i].card, limit); err == nil {
			t.Fatal("wrong key")
		}
		nonce[0] ^= 1
		changed, _, err := EncodeJoinRequestBody(workspace, scope, f.card, name, nil, nonce, limit)
		if err != nil {
			t.Fatal(err)
		}
		if err := VerifyStatementSignature(JoinStatement, changed, sig, f.card, limit); err == nil {
			t.Fatal("wrong nonce accepted")
		}
		if _, err := DecodeJoinRequest(wire[:len(wire)-1], limit); err == nil {
			t.Fatal("truncated record")
		}
	}
}
