package nextwire

import (
	"crypto/sha256"
	"crypto/sha512"

	"github.com/enbu-net/enbu/pkg/artifact"
)

// CandidateContentLocator is an isolated proposed transport reference,
// not the normative current pack-ref, record-ref or device identity.
// Both hashes cover the same exact stored bytes; the SHA256 can locate
// an OCI blob while the SHA384 remains the semantic protocol identity.
// It proves no root ownership or lifetime.
type CandidateContentTransportDigest [32]byte
type CandidateContentLocator struct {
	_         struct{} `cbor:",toarray"`
	Object    ObjectID
	Transport CandidateContentTransportDigest
	Size      uint64
}

func MakeCandidateContentLocator(wire []byte, maxObjectBytes int) (CandidateContentLocator, error) {
	if len(wire) == 0 {
		return CandidateContentLocator{}, artifact.ErrInvalid
	}
	if maxObjectBytes < 0 || len(wire) > maxObjectBytes {
		return CandidateContentLocator{}, ErrPayloadBudget
	}
	return CandidateContentLocator{Object: ObjectID(sha512.Sum384(wire)), Transport: CandidateContentTransportDigest(sha256.Sum256(wire)), Size: uint64(len(wire))}, nil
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
