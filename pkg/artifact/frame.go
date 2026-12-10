package artifact

import (
	"bytes"
	"fmt"

	"github.com/fxamacker/cbor/v2"
)

func encodeFrame(v any) ([]byte, error) {
	enc, err := cbor.CoreDetEncOptions().EncMode()
	if err != nil {
		return nil, err
	}
	b, err := enc.Marshal(v)
	if len(b) > maxFrameBytes {
		return nil, ErrInvalid
	}
	return b, err
}

func decodeFrame(b []byte, v any) error {
	if len(b) > maxFrameBytes {
		return ErrInvalid
	}
	dec, err := (cbor.DecOptions{
		DupMapKey: cbor.DupMapKeyEnforcedAPF, IndefLength: cbor.IndefLengthForbidden,
		TagsMd: cbor.TagsForbidden, ExtraReturnErrors: cbor.ExtraDecErrorUnknownField,
		MaxNestedLevels: 12, MaxArrayElements: 4096, MaxMapPairs: 4096,
	}).DecMode()
	if err != nil {
		return err
	}
	if err := dec.Unmarshal(b, v); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	canonical, err := encodeFrame(v)
	if err != nil || !bytes.Equal(b, canonical) {
		return ErrInvalid
	}
	return nil
}
