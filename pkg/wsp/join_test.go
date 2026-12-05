package wsp

import (
	"errors"
	"testing"
	"time"
)

func TestJoinRequestRoundTrip(t *testing.T) {
	t.Parallel()
	bob := newActor(t, false)
	blob, err := NewJoinRequest(testWorkspace, "", bob.p.Recipient, "", time.Unix(1700000000, 0), bob.signer)
	if err != nil {
		t.Fatal(err)
	}
	req, err := VerifyJoinRequest(testWorkspace, blob)
	if err != nil {
		t.Fatal(err)
	}
	if req.DeviceID() != bob.p.ID || req.Recipient != bob.p.Recipient || req.CreatedAt != 1700000000 {
		t.Fatalf("unexpected request: %+v", req)
	}
}

// A request proves only that its sender holds the signing key it names. It must
// not be accepted for another workspace or with a swapped key. The device it
// names is derived from that key, so a request cannot be filed for another device.
func TestJoinRequestIsBoundToItsSender(t *testing.T) {
	t.Parallel()
	bob, mallory := newActor(t, false), newActor(t, false)
	blob, err := NewJoinRequest(testWorkspace, "", bob.p.Recipient, "", time.Now(), bob.signer)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyJoinRequest("0192f3a0-7c1e-7a55-9d3c-000000000000", blob); !errors.Is(err, ErrInvalid) {
		t.Fatalf("request accepted for another workspace: %v", err)
	}
	signed, _ := DecodeSigned(blob)
	other, _ := NewJoinRequest(testWorkspace, "", mallory.p.Recipient, "", time.Now(), mallory.signer)
	otherSigned, _ := DecodeSigned(other)
	// bob's body (his recipient) under mallory's signature.
	forged, _ := Signed{Body: signed.Body, Signature: otherSigned.Signature}.Encode()
	if _, err := VerifyJoinRequest(testWorkspace, forged); !errors.Is(err, ErrInvalid) {
		t.Fatalf("request with a foreign signature accepted: %v", err)
	}
}

func TestJoinRequestRejectsBadRecipient(t *testing.T) {
	t.Parallel()
	bob := newActor(t, false)
	blob, err := NewJoinRequest(testWorkspace, "", "not an age recipient", "", time.Now(), bob.signer)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyJoinRequest(testWorkspace, blob); !errors.Is(err, ErrInvalid) {
		t.Fatalf("request with an invalid recipient accepted: %v", err)
	}
}

func TestJoinRequestCarriesItsName(t *testing.T) {
	t.Parallel()
	bob := newActor(t, false)
	blob, err := NewJoinRequest(testWorkspace, "bob@laptop", bob.p.Recipient, "", time.Now(), bob.signer)
	if err != nil {
		t.Fatal(err)
	}
	req, err := VerifyJoinRequest(testWorkspace, blob)
	if err != nil || req.Name != "bob@laptop" {
		t.Fatalf("request = %+v, %v", req, err)
	}
	if _, err := NewJoinRequest(testWorkspace, "bob\x1b[2J", bob.p.Recipient, "", time.Now(), bob.signer); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unsafe name signed: %v", err)
	}
	// A request signed with an unsafe name by other software is refused too.
	forged, err := newRequest(JoinRequest{Workspace: testWorkspace, Signing: bob.signer.Public(), Recipient: bob.p.Recipient, Name: "\u202eevil"}, bob.signer)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyJoinRequest(testWorkspace, forged); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unsafe name verified: %v", err)
	}
}
