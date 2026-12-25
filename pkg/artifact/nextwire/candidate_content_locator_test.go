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
	expected, err := hex.DecodeString("8358309343c5aadc4bc419cd9f078f566e2728250cc45bcd89a759eda8083b58c5c55d80b768ce022575f0698d982bf3037c1958205c556717829c903c12c65968890bd2f96fbaceca056997015534992aa023fb29182c")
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
	if len(wire) != 87 {
		t.Fatal(len(wire))
	}
	// Canonical shortest uint and exact fixed digest widths.
	noncanon := append(bytes.Clone(expected[:len(expected)-2]), 0x19, 0, 0x2c)
	if v, err := DecodeCandidateContentLocator(noncanon, 1024); v != nil || err == nil {
		t.Fatal(v, err)
	}
	if v, err := DecodeCandidateContentLocator(append(bytes.Clone(expected), 0), 1024); v != nil || err == nil {
		t.Fatal(v, err)
	}
}
func TestCandidateContentLocatorBothHashesAndResourceBound(t *testing.T) {
	t.Parallel()
	source := []byte("synthetic exact object")
	ref, err := MakeCandidateContentLocator(source, 1024)
	if err != nil {
		t.Fatal(err)
	}
	cases := []CandidateContentLocator{ref, ref, ref}
	cases[0].Object[0] ^= 1
	cases[1].Transport[0] ^= 1
	cases[2].Size++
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
