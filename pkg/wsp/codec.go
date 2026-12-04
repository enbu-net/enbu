// Package wsp implements the workspace security protocol: a signed Control
// DAG naming the trusted principals, signed States for secret ciphertexts,
// and local checkpoints that detect rollback.
//
// Storage is untrusted. A ref is only a locator; signatures are the authority.
package wsp

import (
	"bytes"
	"context"
	"errors"
	"fmt"

	"github.com/fxamacker/cbor/v2"
)

var (
	// ErrInvalid marks an object that failed verification: bad signature, wrong
	// author, malformed or non-canonical encoding.
	ErrInvalid = errors.New("invalid workspace object")
	// ErrUnknownStateControl marks a State that needs a Control absent from
	// the verified view. The State cannot be used or conclusively rejected.
	ErrUnknownStateControl = errors.New("state control is missing from the verified view")
	// ErrRollback marks storage showing less than this client has already
	// accepted, or hiding an object another object depends on. It may be a stale
	// listing: retrying later can succeed.
	ErrRollback = errors.New("storage shows less than this client already accepted")

	encMode = mustEncMode()
	decMode = mustDecMode()
)

func mustEncMode() cbor.EncMode {
	m, err := cbor.CoreDetEncOptions().EncMode()
	if err != nil {
		panic(err) //nolint:forbidigo // fixed options; an error is a programming mistake caught by every test.
	}
	return m
}

func mustDecMode() cbor.DecMode {
	m, err := (cbor.DecOptions{
		DupMapKey:         cbor.DupMapKeyEnforcedAPF,
		IndefLength:       cbor.IndefLengthForbidden,
		TagsMd:            cbor.TagsForbidden,
		UTF8:              cbor.UTF8RejectInvalid,
		ExtraReturnErrors: cbor.ExtraDecErrorUnknownField,
		MaxNestedLevels:   8,
		MaxArrayElements:  4096,
		MaxMapPairs:       64,
	}).DecMode()
	if err != nil {
		panic(err) //nolint:forbidigo // fixed options; an error is a programming mistake caught by every test.
	}
	return m
}

// policyError is how a policy failure reads: invalid when the policy or its
// decision is at fault, which every device finds alike, and an ordinary error
// when the evaluation ran out of time, which says nothing about the Control.
func policyError(what string, err error) error {
	if timedOut(err) {
		return fmt.Errorf("%s: %w", what, err)
	}
	return fmt.Errorf("%w: %s: %w", ErrInvalid, what, err)
}

// timedOut reports whether err is an evaluation that ran out of time or was
// cancelled, rather than a verdict on an object.
func timedOut(err error) bool {
	return errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled)
}

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

// decodeCanonical decodes data into v and requires that re-encoding v yields
// exactly data, so an object has one byte representation and one digest.
func decodeCanonical(data []byte, v any) error {
	if err := decMode.Unmarshal(data, v); err != nil {
		return invalid("decode: %v", err)
	}
	again, err := encMode.Marshal(v)
	if err != nil {
		return invalid("encode: %v", err)
	}
	if !bytes.Equal(data, again) {
		return invalid("non-canonical encoding")
	}
	return nil
}

// Signed is the stored form of a Control or State: the canonical body bytes and
// a signature over them. The signature covers the body only, never a locator.
type Signed struct {
	Body      []byte `cbor:"body"`
	Signature []byte `cbor:"sig"`
}

func (s Signed) Encode() ([]byte, error) { return encMode.Marshal(s) }

// MaxSignedBytes bounds an object read from storage before it is parsed. A
// control with the maximum number of principals is far smaller.
const MaxSignedBytes = 1 << 20

func DecodeSigned(data []byte) (Signed, error) {
	if len(data) > MaxSignedBytes {
		return Signed{}, invalid("object exceeds %d bytes", MaxSignedBytes)
	}
	var s Signed
	if err := decodeCanonical(data, &s); err != nil {
		return Signed{}, err
	}
	if len(s.Body) == 0 || len(s.Signature) == 0 {
		return Signed{}, invalid("missing body or signature")
	}
	return s, nil
}
