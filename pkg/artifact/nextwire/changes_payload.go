package nextwire

import (
	"crypto/sha512"

	"github.com/enbu-net/enbu/pkg/artifact"
)

type Creation struct {
	_      struct{} `cbor:",toarray"`
	Anchor RecordRef
	Nonce  artifact.ID
}

type CommitOrigin struct {
	_        struct{} `cbor:",toarray"`
	Commit   RecordRef
	Author   DeviceID
	Reviewed bool
}

type Edit struct {
	Artifact ArtifactID
	Create   *Creation
	Observed []VersionID
	Base     *VersionID
	Value    *ArtifactValue
}

type ChangesPayload struct {
	ObservedAnchor RecordRef
	Origin         *CommitOrigin
	Edits          []Edit
}

type editWire struct {
	_        struct{} `cbor:",toarray"`
	Artifact ArtifactID
	Create   *Creation
	Observed []VersionID
	Base     *VersionID
	Value    *artifactValueWire
}

type changesWire struct {
	_              struct{} `cbor:",toarray"`
	ObservedAnchor RecordRef
	Origin         *CommitOrigin
	Edits          []editWire
}

// CreatedArtifactID computes only the draft's explicit creation binding;
// it does not prove the referenced Anchor is current, retained, or on
// the verified chain. The statement ID (not its envelope object ID) is
// the deterministic Anchor identity used by the creation formula.
func CreatedArtifactID(c Creation) ArtifactID {
	h := sha512.New384()
	_, _ = h.Write([]byte("enbu.artifact.v1"))
	_, _ = h.Write(c.Anchor.Statement[:])
	_, _ = h.Write(c.Nonce[:])
	var id ArtifactID
	copy(id[:], h.Sum(nil))
	return id
}

func checkChanges(ch *ChangesPayload, budget PayloadBudget) error {
	if ch == nil || len(ch.Edits) == 0 {
		return artifact.ErrInvalid
	}
	counter := newPayloadCounter(budget)
	if !counter.takeItems(len(ch.Edits)) || !counter.takeFixedBytes(len(ch.Edits), 16) {
		return ErrPayloadBudget
	}
	seen := make(map[ArtifactID]bool, len(ch.Edits))
	for i := range ch.Edits {
		e := &ch.Edits[i]
		// Proposed strict local rule, following the model's set of touched
		// artifacts/observed versions: duplicate entries are not distinct
		// edits or additional observation. Never normalize signed order.
		if seen[e.Artifact] {
			return artifact.ErrInvalid
		}
		seen[e.Artifact] = true
		if err := checkEdit(e, counter); err != nil {
			return err
		}
	}
	return nil
}

func checkEdit(e *Edit, c *payloadCounter) error {
	if e.Observed == nil || e.Create != nil && (len(e.Observed) != 0 || CreatedArtifactID(*e.Create) != e.Artifact) || e.Base != nil && e.Base.Artifact != e.Artifact {
		return artifact.ErrInvalid
	}
	if !c.takeItems(len(e.Observed)) || !c.takeFixedBytes(len(e.Observed), 64) {
		return ErrPayloadBudget
	}
	seen := make(map[VersionID]bool, len(e.Observed))
	for _, v := range e.Observed {
		if v.Artifact != e.Artifact || seen[v] {
			return artifact.ErrInvalid
		}
		seen[v] = true
	}
	if e.Value != nil {
		return e.Value.check(c)
	}
	return nil
}

// EncodeChangesPayload emits canonical plaintext whole-Commit changes,
// retaining list order. Creation hash and same-artifact reference checks
// are structural; known-version/Anchor/author eligibility and atomic
// apply/import/receipt semantics require additional state.
func EncodeChangesPayload(ch *ChangesPayload, budget PayloadBudget) ([]byte, error) {
	if err := checkChanges(ch, budget); err != nil {
		return nil, err
	}
	shape := &changesWire{ObservedAnchor: ch.ObservedAnchor, Origin: ch.Origin, Edits: make([]editWire, len(ch.Edits))}
	for i := range ch.Edits {
		e := &ch.Edits[i]
		var v *artifactValueWire
		if e.Value != nil {
			var err error
			v, err = encodeArtifactValue(e.Value, budget)
			if err != nil {
				return nil, err
			}
		}
		shape.Edits[i] = editWire{Artifact: e.Artifact, Create: e.Create, Observed: e.Observed, Base: e.Base, Value: v}
	}
	wire, err := artifact.EncodeBounded(shape, budget.MaxBytes)
	if err != nil {
		return nil, ErrPayloadBudget
	}
	return wire, nil
}

func DecodeChangesPayload(wire []byte, budget PayloadBudget) (*ChangesPayload, error) {
	var shape changesWire
	if err := decodeBudgetedPayload(wire, &shape, budget, len(wire)); err != nil {
		return nil, err
	}
	if len(shape.Edits) > budget.MaxItems {
		return nil, ErrPayloadBudget
	}
	ch := &ChangesPayload{ObservedAnchor: shape.ObservedAnchor, Origin: shape.Origin, Edits: make([]Edit, len(shape.Edits))}
	for i := range shape.Edits {
		e := &shape.Edits[i]
		var v *ArtifactValue
		if e.Value != nil {
			var err error
			v, err = decodeArtifactValue(e.Value, budget)
			if err != nil {
				return nil, err
			}
		}
		ch.Edits[i] = Edit{Artifact: e.Artifact, Create: e.Create, Observed: e.Observed, Base: e.Base, Value: v}
	}
	if err := checkChanges(ch, budget); err != nil {
		return nil, err
	}
	return ch, nil
}
