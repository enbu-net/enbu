package nextwire

import (
	"crypto/sha512"

	"github.com/enbu-net/enbu/pkg/artifact"
)

// TrustEnvelope is an unverified Root, Grant or Anchor signed envelope.
// Verifier is prepared from the exact canonical body but does not prove
// that any signature is authorized or even valid.
type TrustEnvelope struct {
	Ref        RecordRef
	Body       []byte
	Signatures []Signature
	Verifier   *SignatureVerifier
}

func prepareTrustEnvelope(kind StatementKind, record *signedRecord, limit int) (*SignatureVerifier, error) {
	if len(record.Signatures) == 0 || kind == AnchorStatement && len(record.Signatures) != 1 {
		return nil, artifact.ErrInvalid
	}
	switch kind {
	case RootStatement, GrantStatement, AnchorStatement:
	default:
		return nil, artifact.ErrInvalid
	}
	seen := make(map[DeviceID]bool, len(record.Signatures))
	for i := range record.Signatures {
		sig := &record.Signatures[i]
		if seen[sig.Signer] || len(sig.Value) == 0 {
			return nil, artifact.ErrInvalid
		}
		seen[sig.Signer] = true
	}
	return PrepareSignatureVerifier(kind, record.Body, limit)
}

func EncodeTrustEnvelope(kind StatementKind, body []byte, signatures []Signature, limit int) ([]byte, RecordRef, error) {
	record := signedRecord{Body: body, Signatures: signatures}
	if _, err := prepareTrustEnvelope(kind, &record, limit); err != nil {
		return nil, RecordRef{}, err
	}
	wire, err := artifact.EncodeBounded(&record, limit)
	if err != nil {
		return nil, RecordRef{}, err
	}
	return wire, RecordRef{Statement: StatementID(sha512.Sum384(body)), Object: ObjectID(sha512.Sum384(wire))}, nil
}

func DecodeTrustEnvelope(kind StatementKind, wire []byte, limit int) (*TrustEnvelope, error) {
	var record signedRecord
	if err := artifact.DecodeBounded(wire, &record, limit); err != nil {
		return nil, err
	}
	v, err := prepareTrustEnvelope(kind, &record, limit)
	if err != nil {
		return nil, err
	}
	return &TrustEnvelope{
		Ref:  RecordRef{Statement: StatementID(sha512.Sum384(record.Body)), Object: ObjectID(sha512.Sum384(wire))},
		Body: record.Body, Signatures: record.Signatures, Verifier: v,
	}, nil
}
