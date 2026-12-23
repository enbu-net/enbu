package artifact

import (
	"bytes"
	"fmt"

	"github.com/fxamacker/cbor/v2"
)

var frameEncoder, frameEncoderErr = cbor.CoreDetEncOptions().EncMode()
var frameDecoder, frameDecoderErr = (cbor.DecOptions{
	DupMapKey: cbor.DupMapKeyEnforcedAPF, IndefLength: cbor.IndefLengthForbidden,
	TagsMd: cbor.TagsForbidden, ExtraReturnErrors: cbor.ExtraDecErrorUnknownField,
	MaxNestedLevels: 12, MaxArrayElements: 4096, MaxMapPairs: 4096,
}).DecMode()

func EncodeFrame(v any) ([]byte, error) { return EncodeBounded(v, MaxFrameBytes) }

func EncodeBounded(v any, limit int) ([]byte, error) {
	if frameEncoderErr != nil {
		return nil, frameEncoderErr
	}
	b, err := frameEncoder.Marshal(v)
	if len(b) > limit {
		return nil, ErrInvalid
	}
	return b, err
}

func DecodeFrame(b []byte, v any) error { return DecodeBounded(b, v, MaxFrameBytes) }
func DecodeBounded(b []byte, v any, limit int) error {
	if len(b) > limit {
		return ErrInvalid
	}
	if frameDecoderErr != nil {
		return frameDecoderErr
	}
	if err := frameDecoder.Unmarshal(b, v); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	if frameEncoderErr != nil {
		return ErrInvalid
	}
	// The same deterministic encoder writes its output into an exact byte
	// comparator. The encoder owns its temporary buffer; a second full
	// canonical frame copy is unnecessary when we only compare it. Keep the
	// input length check above: exact equality also bounds the canonical encoding.
	match := frameMatch{remaining: b}
	if err := frameEncoder.NewEncoder(&match).Encode(v); err != nil || len(match.remaining) != 0 {
		return ErrInvalid
	}
	return nil
}

// frameMatch accepts only the exact original bytes in order. Input size is
// checked by DecodeBounded, so equality also enforces the encoding limit.
type frameMatch struct {
	remaining []byte
}

func (m *frameMatch) Write(p []byte) (int, error) {
	if len(p) > len(m.remaining) || !bytes.Equal(p, m.remaining[:len(p)]) {
		return 0, ErrInvalid
	}
	m.remaining = m.remaining[len(p):]
	return len(p), nil
}
