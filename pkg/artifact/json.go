package artifact

import (
	"encoding/hex"
	"encoding/json"
)

// The CLI prints the same lowercase addresses that commands accept. These
// JSON methods leave the signed CBOR byte strings unchanged.
func (id ID) MarshalJSON() ([]byte, error)        { return json.Marshal(hex.EncodeToString(id[:])) }
func (id Digest) MarshalJSON() ([]byte, error)    { return json.Marshal(hex.EncodeToString(id[:])) }
func (id *ID) UnmarshalJSON(raw []byte) error     { return decodeAddress(raw, id[:]) }
func (id *Digest) UnmarshalJSON(raw []byte) error { return decodeAddress(raw, id[:]) }

func decodeAddress(raw, dst []byte) error {
	var s string
	if err := json.Unmarshal(raw, &s); err != nil || len(s) != len(dst)*2 {
		return ErrInvalid
	}
	value, err := hex.DecodeString(s)
	if err != nil || hex.EncodeToString(value) != s {
		return ErrInvalid
	}
	copy(dst, value)
	return nil
}
