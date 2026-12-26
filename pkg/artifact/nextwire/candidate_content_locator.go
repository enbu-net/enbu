package nextwire

import (
	"crypto/sha256"

	"github.com/enbu-net/enbu/pkg/artifact"
)

// CandidateContentLocator is a local read budget and object descriptor.
// The normative protocol ObjectID is the SHA-256 OCI blob digest itself.
// Size is checked independently; this descriptor confers no ownership or lifetime.
type CandidateContentLocator struct {
	_      struct{} `cbor:",toarray"`
	Object ObjectID
	Size   uint64
}

func MakeCandidateContentLocator(wire []byte, maxObjectBytes int) (CandidateContentLocator, error) {
	if len(wire) == 0 {
		return CandidateContentLocator{}, artifact.ErrInvalid
	}
	if maxObjectBytes < 0 || len(wire) > maxObjectBytes {
		return CandidateContentLocator{}, ErrPayloadBudget
	}
	return CandidateContentLocator{Object: ObjectID(sha256.Sum256(wire)), Size: uint64(len(wire))}, nil
}
func EncodeCandidateContentLocator(v *CandidateContentLocator, maxWireBytes int) ([]byte, error) {
	if v == nil || v.Size == 0 {
		return nil, artifact.ErrInvalid
	}
	return artifact.EncodeBounded(v, maxWireBytes)
}
func DecodeCandidateContentLocator(wire []byte, maxWireBytes int) (*CandidateContentLocator, error) {
	var v CandidateContentLocator
	if err := artifact.DecodeBounded(wire, &v, maxWireBytes); err != nil {
		return nil, err
	}
	if v.Size == 0 {
		return nil, artifact.ErrInvalid
	}
	return &v, nil
}
func VerifyCandidateContentLocator(v *CandidateContentLocator, wire []byte, maxObjectBytes int) error {
	if v == nil || v.Size == 0 {
		return artifact.ErrInvalid
	}
	if maxObjectBytes < 0 || v.Size > uint64(maxObjectBytes) || len(wire) > maxObjectBytes {
		return ErrPayloadBudget
	}
	actual, err := MakeCandidateContentLocator(wire, maxObjectBytes)
	if err != nil {
		return err
	}
	if actual != *v {
		return artifact.ErrInvalid
	}
	return nil
}
