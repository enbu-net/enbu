package signing

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"testing"
)

// BenchmarkSigners measures the two composite device keys and their
// classical halves. The message is the size of a typical signed State, and
// every verification forgets the ones before, as a process that just started
// does.
func BenchmarkSigners(b *testing.B) {
	msg := make([]byte, 512)
	if _, err := rand.Read(msg); err != nil {
		b.Fatal(err)
	}
	seed := make([]byte, SoftwareSeedSize)
	if _, err := rand.Read(seed); err != nil {
		b.Fatal(err)
	}
	software, err := NewSoftwareSigner(seed)
	if err != nil {
		b.Fatal(err)
	}
	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		b.Fatal(err)
	}
	p256, err := NewP256Signer(ecKey)
	if err != nil {
		b.Fatal(err)
	}
	hardware, err := NewCompositeSigner(seed, p256)
	if err != nil {
		b.Fatal(err)
	}
	for _, s := range []struct {
		name   string
		signer Signer
	}{{"mldsa87-ed25519", software}, {"mldsa87-p256", hardware}} {
		sig, err := s.signer.Sign(DomainState, msg)
		if err != nil {
			b.Fatal(err)
		}
		b.Run(s.name+"/sign", func(b *testing.B) {
			for b.Loop() {
				if _, err := s.signer.Sign(DomainState, msg); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportMetric(float64(len(sig)), "sig-bytes")
			b.ReportMetric(float64(len(s.signer.Public().Bytes)), "pubkey-bytes")
		})
		b.Run(s.name+"/verify", func(b *testing.B) {
			for b.Loop() {
				ForgetVerified()
				if err := Verify(s.signer.Public(), DomainState, msg, sig); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
