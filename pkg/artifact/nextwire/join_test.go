package nextwire

import (
	"bytes"
	"encoding/hex"
	"strings"
	"testing"
)

func TestJoinRequestCanonicalTranscriptAndSigner(t *testing.T) {
	t.Parallel()
	fs := signerFixtures(t)
	for i, f := range fs {
		workspace, scope := WorkspaceID{1}, ScopeID{2}
		name := []byte{0x11, 0x22}
		body, id, err := EncodeJoinRequestBody(workspace, scope, f.card, name, nil, limit)
		if err != nil || id != f.id {
			t.Fatal(err)
		}
		direct := directArray(directText("enbu.join"), []byte{1}, directBstr(workspace[:]), directBstr(scope[:]), directCard(t, []string{"ed25519", "p256"}[i]), directBstr(name), []byte{0xf6})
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
		if err != nil || decoded.Ref != ref || decoded.Device != id {
			t.Fatal(err)
		}
		if err := VerifyStatementSignature(JoinStatement, decoded.Body, decoded.Signature, &decoded.Request.Card, limit); err != nil {
			t.Fatal(err)
		}
		if err := VerifyStatementSignature(JoinStatement, body, sig, fs[1-i].card, limit); err == nil {
			t.Fatal("wrong key")
		}
		pause := PauseID{3}
		changed, _, err := EncodeJoinRequestBody(workspace, scope, f.card, name, &pause, limit)
		if err != nil {
			t.Fatal(err)
		}
		if err := VerifyStatementSignature(JoinStatement, changed, sig, f.card, limit); err == nil {
			t.Fatal("changed pause accepted")
		}
		if _, err := DecodeJoinRequest(wire[:len(wire)-1], limit); err == nil {
			t.Fatal("truncated record")
		}
	}
}

func TestJoinRequestRefusesACarriedCode(t *testing.T) {
	t.Parallel()
	f := signerFixtures(t)[0]
	carried := directArray(directText(joinKind), []byte{1}, directBstr(make([]byte, 16)), directBstr(make([]byte, 16)), directCard(t, "ed25519"), directBstr([]byte{1}), []byte{0xf6}, directBstr(make([]byte, 16)))
	if _, err := SignStatement(JoinStatement, carried, f.card, f.signer, limit); err == nil {
		t.Fatal("accepted a request that carries its own comparison code")
	}
}

func TestJoinComparisonCodeComesFromTheCard(t *testing.T) {
	t.Parallel()
	codes := make(map[string]bool)
	for _, f := range signerFixtures(t) {
		body, id, err := EncodeJoinRequestBody(WorkspaceID{1}, ScopeID{2}, f.card, []byte{1}, nil, limit)
		if err != nil {
			t.Fatal(err)
		}
		sig, err := SignStatement(JoinStatement, body, f.card, f.signer, limit)
		if err != nil {
			t.Fatal(err)
		}
		wire, _, err := EncodeJoinRequestEnvelope(body, sig, limit)
		if err != nil {
			t.Fatal(err)
		}
		join, err := DecodeJoinRequest(wire, limit)
		if err != nil {
			t.Fatal(err)
		}
		code := join.ComparisonCode()
		if strings.ReplaceAll(code, "-", "") != hex.EncodeToString(id[:16]) || codes[code] {
			t.Fatalf("comparison code = %q", code)
		}
		codes[code] = true
	}
}
