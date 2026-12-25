package nextwire

import "github.com/enbu-net/enbu/pkg/artifact"

// The deletion plan is a supplied exact list of object IDs, not statement
// IDs. Duplicate object IDs are rejected as a proposed strict set-shape
// rule; no order normalization or actual deletion is performed.
func checkDeletionPlan(ids []ObjectID, budget PayloadBudget) error {
	if ids == nil {
		return artifact.ErrInvalid
	}
	if budget.MaxItems < 0 || budget.MaxBytes < 0 || len(ids) > budget.MaxItems || len(ids) > budget.MaxBytes/digestWireBytes {
		return ErrPayloadBudget
	}
	seen := make(map[ObjectID]bool, len(ids))
	for _, id := range ids {
		if seen[id] {
			return artifact.ErrInvalid
		}
		seen[id] = true
	}
	return nil
}
func EncodeDeletionPlan(ids []ObjectID, budget PayloadBudget) ([]byte, error) {
	if err := checkDeletionPlan(ids, budget); err != nil {
		return nil, err
	}
	wire, err := artifact.EncodeBounded(ids, budget.MaxBytes)
	if err != nil {
		return nil, ErrPayloadBudget
	}
	return wire, nil
}
func DecodeDeletionPlan(wire []byte, budget PayloadBudget) ([]ObjectID, error) {
	var ids []ObjectID
	if err := decodeBudgetedPayload(wire, &ids, budget, len(wire)/digestWireBytes); err != nil {
		return nil, err
	}
	if err := checkDeletionPlan(ids, budget); err != nil {
		return nil, err
	}
	return ids, nil
}
