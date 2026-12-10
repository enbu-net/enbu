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

func encodeFrame(v any) ([]byte, error) { return encodeBounded(v, maxFrameBytes) }

func encodeBounded(v any, limit int) ([]byte, error) {
	if frameEncoderErr != nil {
		return nil, frameEncoderErr
	}
	b, err := frameEncoder.Marshal(v)
	if len(b) > limit {
		return nil, ErrInvalid
	}
	return b, err
}

func decodeFrame(b []byte, v any) error { return decodeBounded(b, v, maxFrameBytes) }
func decodeBounded(b []byte, v any, limit int) error {
	if len(b) > limit {
		return ErrInvalid
	}
	if frameDecoderErr != nil {
		return frameDecoderErr
	}
	if err := frameDecoder.Unmarshal(b, v); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	canonical, err := encodeBounded(v, limit)
	if err != nil || !bytes.Equal(b, canonical) {
		return ErrInvalid
	}
	return nil
}
