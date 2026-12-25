package nextwire

import (
	"bytes"
	"errors"
	"fmt"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/fxamacker/cbor/v2"
)

// ErrPayloadBudget is a local resource outcome, not a determination that
// protocol data is invalid. Retry with a suitable bound or resume work;
// do not quarantine, clear lists or advance a durable receipt frontier.
var ErrPayloadBudget = errors.New("next wire payload exceeds local decode/work budget")

type PayloadBudget struct {
	MaxBytes int
	MaxItems int
}

// decodeBudgetedPayload keeps the existing deterministic CBOR rules,
// configuring fxamacker's pre-validation array/map limits per invocation.
// maxArrayItems is additionally bounded by the caller's schema-specific
// minimum byte count per item (or the entire wire's byte count for mixed
// nested arrays). The decoder's minimum legal array/map limit is 16;
// stricter aggregate semantic item budgets are checked after decode.
// Claimed oversized lengths fail the decoder's well-formedness pass
// before it allocates the declared array.
func decodeBudgetedPayload(wire []byte, target any, budget PayloadBudget, maxArrayItems int) error {
	if budget.MaxBytes < 0 || budget.MaxItems < 0 || len(wire) > budget.MaxBytes {
		return ErrPayloadBudget
	}
	limit := max(16, min(maxArrayItems, budget.MaxItems, 2147483647))
	decoder, err := (cbor.DecOptions{DupMapKey: cbor.DupMapKeyEnforcedAPF, IndefLength: cbor.IndefLengthForbidden,
		TagsMd: cbor.TagsForbidden, ExtraReturnErrors: cbor.ExtraDecErrorUnknownField, MaxNestedLevels: 12,
		MaxArrayElements: limit, MaxMapPairs: limit}).DecMode()
	if err != nil {
		return err
	}
	if err = decoder.Unmarshal(wire, target); err != nil {
		var arrayErr *cbor.MaxArrayElementsError
		var mapErr *cbor.MaxMapPairsError
		if errors.As(err, &arrayErr) || errors.As(err, &mapErr) {
			return ErrPayloadBudget
		}
		return fmt.Errorf("%w: %w", artifact.ErrInvalid, err)
	}
	canonical, err := artifact.EncodeBounded(target, budget.MaxBytes)
	if err != nil || !bytes.Equal(wire, canonical) {
		return artifact.ErrInvalid
	}
	return nil
}
