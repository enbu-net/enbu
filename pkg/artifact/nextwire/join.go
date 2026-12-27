package nextwire

import (
	"crypto/sha256"
	"encoding/hex"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/signing"
)

const joinKind = "enbu.join"

// JoinRequest is the exact candidate CDDL public join statement. Name is
// opaque age-encrypted bytes addressed to the actual scope Authority;
// a structural record alone does not prove possession or approval.
type JoinRequest struct {
	_         struct{} `cbor:",toarray"`
	Kind      string
	Version   uint64
	Workspace WorkspaceID
	Scope     ScopeID
	Card      DeviceCard
	Name      []byte
	Pause     *PauseID
}
type UnverifiedJoinRequest struct {
	Ref       RecordRef
	Device    DeviceID
	Request   JoinRequest
	Body      []byte
	Signature Signature
}

// ComparisonCode is what both sides of a join show: the first 128 bits of the
// device ID. It is derived from the card, never carried by the request, so a
// request holding another card shows another code.
func (j *UnverifiedJoinRequest) ComparisonCode() string {
	return signing.DeviceID(hex.EncodeToString(j.Device[:])).Fingerprint()
}

func (j *JoinRequest) validate(limit int) (DeviceID, error) {
	if j == nil || j.Kind != joinKind || j.Version != version || len(j.Name) == 0 {
		return DeviceID{}, artifact.ErrInvalid
	}
	_, id, err := cardWire(&j.Card, limit)
	return id, err
}
func EncodeJoinRequestBody(workspace WorkspaceID, scope ScopeID, card *DeviceCard, name []byte, pause *PauseID, limit int) ([]byte, DeviceID, error) {
	if card == nil {
		return nil, DeviceID{}, artifact.ErrInvalid
	}
	body := &JoinRequest{Kind: joinKind, Version: version, Workspace: workspace, Scope: scope, Card: *card, Name: name, Pause: pause}
	id, err := body.validate(limit)
	if err != nil {
		return nil, DeviceID{}, err
	}
	raw, err := artifact.EncodeBounded(body, limit)
	return raw, id, err
}
func decodeJoinRequestBody(raw []byte, limit int) (*JoinRequest, DeviceID, error) {
	var body JoinRequest
	if err := artifact.DecodeBounded(raw, &body, limit); err != nil {
		return nil, DeviceID{}, err
	}
	id, err := body.validate(limit)
	if err != nil {
		return nil, DeviceID{}, err
	}
	return &body, id, nil
}
func EncodeJoinRequestEnvelope(body []byte, sig Signature, limit int) ([]byte, RecordRef, error) {
	_, id, err := decodeJoinRequestBody(body, limit)
	if err != nil {
		return nil, RecordRef{}, err
	}
	if sig.Signer != id || len(sig.Value) == 0 {
		return nil, RecordRef{}, artifact.ErrInvalid
	}
	raw, err := artifact.EncodeBounded(&signedRecord{Body: body, Signatures: []Signature{sig}}, limit)
	if err != nil {
		return nil, RecordRef{}, err
	}
	return raw, RecordRef{Statement: StatementID(sha256.Sum256(body)), Object: ObjectID(sha256.Sum256(raw))}, nil
}
func DecodeJoinRequest(raw []byte, limit int) (*UnverifiedJoinRequest, error) {
	var envelope signedRecord
	if err := artifact.DecodeBounded(raw, &envelope, limit); err != nil {
		return nil, err
	}
	body, id, err := decodeJoinRequestBody(envelope.Body, limit)
	if err != nil {
		return nil, err
	}
	if len(envelope.Signatures) != 1 || envelope.Signatures[0].Signer != id || len(envelope.Signatures[0].Value) == 0 {
		return nil, artifact.ErrInvalid
	}
	return &UnverifiedJoinRequest{Ref: RecordRef{Statement: StatementID(sha256.Sum256(envelope.Body)), Object: ObjectID(sha256.Sum256(raw))}, Device: id, Request: *body, Body: envelope.Body, Signature: envelope.Signatures[0]}, nil
}
