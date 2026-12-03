package signing

import (
	"bytes"
	"crypto/mldsa"
	"errors"
	"testing"
)

func TestCompositeKeyAndSignatureSizes(t *testing.T) {
	t.Parallel()
	for name, s := range signers(t) {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			classical := classicalSigners(t)[name].Public()
			pk := s.Public()
			if len(pk.Bytes) != mldsa.MLDSA87PublicKeySize+len(classical.Bytes) {
				t.Fatalf("key is %d bytes", len(pk.Bytes))
			}
			sig, err := s.Sign(DomainState, []byte("b"))
			if err != nil {
				t.Fatal(err)
			}
			if len(sig) != mldsa.MLDSA87SignatureSize+64 {
				t.Fatalf("signature is %d bytes", len(sig))
			}
		})
	}
}

// Both halves must verify: a signature missing or swapping either half fails.
func TestCompositeNeedsBothHalves(t *testing.T) {
	t.Parallel()
	a, b := signers(t)["ed25519"], signers(t)["ed25519"]
	sigA, _ := a.Sign(DomainState, []byte("b"))
	sigB, _ := b.Sign(DomainState, []byte("b"))
	n := mldsa.MLDSA87SignatureSize
	pqA := append([]byte(nil), sigA[:n]...)
	spliced := append(append([]byte(nil), sigA[:n]...), sigB[n:]...)
	for label, sig := range map[string][]byte{
		"ML-DSA half only":         pqA,
		"classical half only":      sigA[n:],
		"another key's classical":  spliced,
		"another key's ML-DSA":     append(append([]byte(nil), sigB[:n]...), sigA[n:]...),
		"classical half truncated": sigA[:len(sigA)-1],
	} {
		if err := Verify(a.Public(), DomainState, []byte("b"), sig); !errors.Is(err, ErrInvalidSignature) {
			t.Errorf("%s: %v", label, err)
		}
	}
}

// A classical key is never a device key, and a classical signature over the
// same bytes is not a composite one.
func TestClassicalKeysAreNotDeviceKeys(t *testing.T) {
	t.Parallel()
	for name, c := range classicalSigners(t) {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if err := c.Public().Validate(); !errors.Is(err, ErrInvalidKey) {
				t.Fatalf("Validate(classical) = %v", err)
			}
			sig, _ := c.Sign(DomainState, []byte("b"))
			if err := Verify(c.Public(), DomainState, []byte("b"), sig); !errors.Is(err, ErrInvalidKey) {
				t.Fatalf("Verify(classical) = %v", err)
			}
		})
	}
}

// The classical half signs under its own domain and names the composite
// algorithm and the outer domain, so it is not a signature of the outer
// message by the bare classical key.
func TestClassicalHalfIsBoundToTheComposite(t *testing.T) {
	t.Parallel()
	c := classicalSigners(t)["ed25519"]
	s, err := NewCompositeSigner(bytes.Repeat([]byte{1}, MLDSASeedSize), c)
	if err != nil {
		t.Fatal(err)
	}
	sig, _ := s.Sign(DomainState, []byte("b"))
	half := sig[mldsa.MLDSA87SignatureSize:]
	if verifyClassical(c.Public(), DomainState, []byte("b"), half) == nil {
		t.Fatal("the classical half verifies as a plain signature of the message")
	}
	inner := compositeMessage(MLDSA87Ed25519, DomainState, []byte("b"))
	if err := verifyClassical(c.Public(), compositeDomain, inner, half); err != nil {
		t.Fatalf("classical half does not sign the composite message: %v", err)
	}
}

func TestSoftwareSignerIsAFunctionOfItsSeed(t *testing.T) {
	t.Parallel()
	seed := bytes.Repeat([]byte{3}, SoftwareSeedSize)
	a, err := NewSoftwareSigner(seed)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := NewSoftwareSigner(seed)
	other, _ := NewSoftwareSigner(bytes.Repeat([]byte{4}, SoftwareSeedSize))
	if !a.Public().Equal(b.Public()) || a.Public().Equal(other.Public()) {
		t.Fatal("software key is not a function of its seed")
	}
	if a.Public().Alg != MLDSA87Ed25519 || a.Public().Validate() != nil {
		t.Fatalf("software key %q is not a valid composite", a.Public().Alg)
	}
	s1, _ := a.Sign(DomainState, []byte("b"))
	s2, _ := b.Sign(DomainState, []byte("b"))
	if !bytes.Equal(s1, s2) {
		t.Fatal("signing is not deterministic")
	}
	if _, err := NewSoftwareSigner(seed[:31]); !errors.Is(err, ErrInvalidKey) {
		t.Fatalf("short seed: %v", err)
	}
}

func TestCompositeSignerRejectsBadInputs(t *testing.T) {
	t.Parallel()
	seed := make([]byte, MLDSASeedSize)
	if _, err := NewCompositeSigner(seed, nil); !errors.Is(err, ErrInvalidKey) {
		t.Fatalf("nil classical: %v", err)
	}
	composite := signers(t)["p256"]
	if _, err := NewCompositeSigner(seed, composite); !errors.Is(err, ErrInvalidKey) {
		t.Fatalf("composite as the classical half: %v", err)
	}
	if _, err := NewCompositeSigner(seed[:5], classicalSigners(t)["p256"]); !errors.Is(err, ErrInvalidKey) {
		t.Fatalf("short seed: %v", err)
	}
	for label, pk := range map[string]PublicKey{
		"short composite":   {Alg: MLDSA87P256, Bytes: make([]byte, mldsa.MLDSA87PublicKeySize)},
		"bad classical":     {Alg: MLDSA87P256, Bytes: make([]byte, mldsa.MLDSA87PublicKeySize+33)},
		"long ed25519 half": {Alg: MLDSA87Ed25519, Bytes: append(composite.Public().Bytes[:mldsa.MLDSA87PublicKeySize:mldsa.MLDSA87PublicKeySize], make([]byte, 33)...)},
	} {
		if err := pk.Validate(); !errors.Is(err, ErrInvalidKey) {
			t.Errorf("%s: %v", label, err)
		}
	}
}
