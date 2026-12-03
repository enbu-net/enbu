package wsp

import "testing"

// Objects come from untrusted storage: the decoders refuse what is not
// canonical and never panic, and what they accept encodes back the same.
func FuzzDecodeSigned(f *testing.F) {
	seed, err := Signed{Body: []byte{0xa0}, Signature: []byte{1}}.Encode()
	if err != nil {
		f.Fatal(err)
	}
	f.Add(seed)
	f.Add([]byte{0xa0})
	f.Fuzz(func(t *testing.T, data []byte) {
		s, err := DecodeSigned(data)
		if err != nil {
			return
		}
		again, err := s.Encode()
		if err != nil || string(again) != string(data) {
			t.Fatalf("decode(%x) re-encodes to %x (%v)", data, again, err)
		}
	})
}

func FuzzDecodeControl(f *testing.F) {
	f.Add([]byte{0xa0})
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, body []byte) {
		_, _ = decodeControl(body, nil)
	})
}

func FuzzDecodeState(f *testing.F) {
	f.Add([]byte{0xa0})
	f.Fuzz(func(t *testing.T, body []byte) {
		var s State
		if decodeCanonical(body, &s) == nil {
			_ = s.validate()
		}
	})
}
