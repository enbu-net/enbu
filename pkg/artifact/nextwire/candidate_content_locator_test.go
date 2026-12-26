package nextwire

import (
	"bytes"
	"encoding/hex"
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
)

func TestCandidateContentLocatorIndependentVector(t *testing.T) {
	t.Parallel()
	source := []byte("enbu next candidate exact object vector v1\x00\xff")
	expected, err := hex.DecodeString("8258205c556717829c903c12c65968890bd2f96fbaceca056997015534992aa023fb29182c")
	if err != nil {
		t.Fatal(err)
	}
	actual, err := MakeCandidateContentLocator(source, 1024)
	if err != nil {
		t.Fatal(err)
	}
	wire, err := EncodeCandidateContentLocator(&actual, 1024)
	if err != nil || !bytes.Equal(wire, expected) {
		t.Fatal(err, hex.EncodeToString(wire))
	}
	decoded, err := DecodeCandidateContentLocator(expected, 1024)
	if err != nil || *decoded != actual {
		t.Fatal(decoded, err)
	}
	if err = VerifyCandidateContentLocator(decoded, source, 1024); err != nil {
		t.Fatal(err)
	}
	if len(wire) != 37 {
		t.Fatal(len(wire))
	}
	// Canonical shortest uint and exact fixed digest widths.
	// The previous dual-hash [SHA384, SHA256, size] wire is obsolete.
	old := directArray(directBstr(bytes.Repeat([]byte{1}, 48)), directBstr(bytes.Repeat([]byte{2}, 32)), []byte{1})
	if v, err := DecodeCandidateContentLocator(old, 1024); v != nil || err == nil {
		t.Fatal("old dual reference accepted", v, err)
	}
	for _, n := range []int{31, 33, 48} {
		old := directArray(directBstr(bytes.Repeat([]byte{1}, n)), []byte{1})
		if v, err := DecodeCandidateContentLocator(old, 1024); v != nil || err == nil {
			t.Fatal("wrong digest width accepted", n, v, err)
		}
	}
	noncanon := append(bytes.Clone(expected[:len(expected)-2]), 0x19, 0, 0x2c)
	if v, err := DecodeCandidateContentLocator(noncanon, 1024); v != nil || err == nil {
		t.Fatal(v, err)
	}
	if v, err := DecodeCandidateContentLocator(append(bytes.Clone(expected), 0), 1024); v != nil || err == nil {
		t.Fatal(v, err)
	}
}
func TestCandidateContentLocatorDigestAndResourceBound(t *testing.T) {
	t.Parallel()
	source := []byte("synthetic exact object")
	ref, err := MakeCandidateContentLocator(source, 1024)
	if err != nil {
		t.Fatal(err)
	}
	cases := []CandidateContentLocator{ref, ref}
	cases[0].Object[0] ^= 1
	cases[1].Size++
	for _, wrong := range cases {
		if err := VerifyCandidateContentLocator(&wrong, source, 1024); !errors.Is(err, artifact.ErrInvalid) {
			t.Fatal(err)
		}
	}
	if err := VerifyCandidateContentLocator(&ref, source, len(source)-1); !errors.Is(err, ErrPayloadBudget) {
		t.Fatal(err)
	}
	// A canonical large claimed length is a local read-budget outcome,
	// not a determination that the future protocol object is malformed.
	large := ref
	large.Size = ^uint64(0)
	wire, err := EncodeCandidateContentLocator(&large, 1024)
	if err != nil {
		t.Fatal(err)
	}
	v, err := DecodeCandidateContentLocator(wire, 1024)
	if err != nil || v.Size != large.Size {
		t.Fatal(v, err)
	}
	if err = VerifyCandidateContentLocator(v, source, 1024); !errors.Is(err, ErrPayloadBudget) {
		t.Fatal(err)
	}
}
