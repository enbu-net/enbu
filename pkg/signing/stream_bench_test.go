package signing

import (
	"bytes"
	"fmt"
	"testing"
)

func BenchmarkVerifyRememberedLarge(b *testing.B) {
	signer, err := NewSoftwareSigner(make([]byte, SoftwareSeedSize))
	if err != nil {
		b.Fatal(err)
	}
	defer signer.Close()
	pk := signer.Public()
	for _, size := range []int{512, 1 << 20, 6 << 20} {
		b.Run(fmt.Sprint(size), func(b *testing.B) {
			body := bytes.Repeat([]byte{0x5a}, size)
			sig, err := signer.Sign(DomainState, body)
			if err != nil {
				b.Fatal(err)
			}
			if err := Verify(pk, DomainState, body, sig); err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			b.SetBytes(int64(size))
			for b.Loop() {
				if err := Verify(pk, DomainState, body, sig); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
