package repository

import (
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/fxamacker/cbor/v2"
)

// Replica holds only local state. It is never decoded from remote objects.
// The app binds its encrypted bytes to the same transaction as the proofs.
type Replica struct {
	Control  artifact.Digest
	Keys     artifact.Digest
	Receipts []artifact.Receipt
	Values   []artifact.Candidate
	Current  []artifact.Digest
}

// EncodeReplica snapshots metadata and inline values for incremental replay.
// Large views fall back to discovery; a replica is always replaceable.
func (w *Workspace) EncodeReplica() ([]byte, error) {
	if w.preview {
		return nil, artifact.ErrDependency
	}
	var size int
	r := Replica{Control: w.ControlID(), Keys: w.KeysID(), Receipts: w.register.Receipts()}
	for i := range r.Receipts {
		receipt := &r.Receipts[i]
		v, parents := receipt.Version, receipt.Observed
		size += len(parents)*64 + len(receipt.Origins)*48 + 128
		if value, present := w.values[v]; present {
			if value != nil && value.Material.Inline != nil {
				size += len(*value.Material.Inline)
			}
			r.Values = append(r.Values, artifact.Candidate{Version: v, Value: value})
		}
		if size > replicaBytes {
			return nil, nil
		}
	}
	for id := range w.current {
		r.Current = append(r.Current, id)
	}
	raw, err := cbor.Marshal(&r)
	if len(raw) > replicaBytes {
		return nil, nil
	}
	return raw, err
}

const replicaBytes = 16 << 20

func (w *Workspace) restoreReplica(raw []byte, accepted []artifact.Proof) bool {
	if len(raw) == 0 || len(raw) > replicaBytes {
		return false
	}
	var r Replica
	if cbor.Unmarshal(raw, &r) != nil || r.Control != w.ControlID() || r.Keys != w.KeysID() {
		return false
	}
	next, err := artifact.ReplayReceipts(r.Receipts)
	if err != nil {
		return false
	}

	if !slices.Equal(next.Proofs(), accepted) {
		return false
	}
	for i := range r.Values {
		v := &r.Values[i]
		if !next.Known(v.Version) || v.Value != nil && !v.Value.Valid() {
			return false
		}
	}
	for _, id := range r.Current {
		if !next.Applied(id) {
			return false
		}
	}
	w.register = &next
	for i := range r.Values {
		v := &r.Values[i]
		w.values[v.Version] = v.Value
	}
	for _, id := range r.Current {
		w.current[id] = true
	}
	return true
}
