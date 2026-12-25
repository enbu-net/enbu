package nextwire

import (
	"bytes"
	"sort"

	"github.com/enbu-net/enbu/pkg/artifact"
)

// CoverageDelta is one cut's exact plaintext covered/handled statement
// sets, never a carry-forward receipt history. The decoder does not
// establish that the cut actually applied or certified any Commit.
type CoverageDelta struct {
	_       struct{} `cbor:",toarray"`
	Covered []StatementID
	Handles []StatementID
}

func sortedStatements(ids []StatementID) bool {
	if ids == nil {
		return false
	}
	for i := 1; i < len(ids); i++ {
		if bytes.Compare(ids[i-1][:], ids[i][:]) >= 0 {
			return false
		}
	}
	return true
}
func (d *CoverageDelta) validShape() bool {
	if d == nil || !sortedStatements(d.Covered) || !sortedStatements(d.Handles) {
		return false
	}
	// next_cut constructs certified from stored excluding cov, then
	// excludes cov again. Intersecting covered and handles is redundant
	// and violates the distinct sets meaning of this one cut.
	for i, j := 0, 0; i < len(d.Covered) && j < len(d.Handles); {
		cmp := bytes.Compare(d.Covered[i][:], d.Handles[j][:])
		if cmp == 0 {
			return false
		}
		if cmp < 0 {
			i++
		} else {
			j++
		}
	}
	return true
}
func coverageFits(delta *CoverageDelta, budget PayloadBudget) bool {
	return budget.MaxBytes >= 0 && budget.MaxItems >= 0 && len(delta.Covered) <= budget.MaxItems && len(delta.Handles) <= budget.MaxItems-len(delta.Covered)
}

func EncodeCoverageDelta(delta *CoverageDelta, budget PayloadBudget) ([]byte, error) {
	if delta == nil {
		return nil, artifact.ErrInvalid
	}
	if !coverageFits(delta, budget) {
		return nil, ErrPayloadBudget
	}
	// Every canonical digest occupies exactly digestWireBytes. Reject
	// payloads over the byte budget before serializing those arrays.
	total := len(delta.Covered) + len(delta.Handles)
	if total > budget.MaxBytes/digestWireBytes {
		return nil, ErrPayloadBudget
	}
	if !delta.validShape() {
		return nil, artifact.ErrInvalid
	}
	wire, err := artifact.EncodeBounded(delta, budget.MaxBytes)
	if err != nil {
		return nil, ErrPayloadBudget
	}
	return wire, nil
}
func DecodeCoverageDelta(wire []byte, budget PayloadBudget) (*CoverageDelta, error) {
	var delta CoverageDelta
	if err := decodeBudgetedPayload(wire, &delta, budget, len(wire)/digestWireBytes); err != nil {
		return nil, err
	}
	if !coverageFits(&delta, budget) {
		return nil, ErrPayloadBudget
	}
	if !delta.validShape() {
		return nil, artifact.ErrInvalid
	}
	return &delta, nil
}
func containsStatement(ids []StatementID, id StatementID) bool {
	i := sort.Search(len(ids), func(i int) bool { return bytes.Compare(ids[i][:], id[:]) >= 0 })
	return i < len(ids) && ids[i] == id
}

// ContainsCovered/ContainsHandled classify membership of the supplied
// sorted delta only. A negative says nothing about another cut/horizon.
func (d *CoverageDelta) ContainsCovered(id StatementID) bool {
	return d != nil && containsStatement(d.Covered, id)
}
func (d *CoverageDelta) ContainsHandled(id StatementID) bool {
	return d != nil && containsStatement(d.Handles, id)
}
