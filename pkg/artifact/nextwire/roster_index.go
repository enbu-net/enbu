package nextwire

import (
	"bytes"

	"github.com/enbu-net/enbu/pkg/artifact"
)

// RosterRef names a page Pack, its lowest Person ID and its opaque
// sealed page key. The key's AEAD format/authentication is deliberately
// not established by this plaintext codec.
type RosterRef struct {
	_     struct{} `cbor:",toarray"`
	First PersonID
	Page  ObjectID
	Key   []byte
}

// MaxRosterIndexRefs matches the shared bounded CBOR decoder's maximum
// array cardinality. Keep the writer and reader limits symmetric.
const MaxRosterIndexRefs = 4096

func validRosterIndex(entries []RosterRef) bool {
	if entries == nil || len(entries) > MaxRosterIndexRefs {
		return false
	}
	seen := make(map[ObjectID]bool, len(entries))
	for i := range entries {
		e := &entries[i]
		if len(e.Key) == 0 || seen[e.Page] || (i > 0 && bytes.Compare(entries[i-1].First[:], e.First[:]) >= 0) {
			return false
		}
		seen[e.Page] = true
	}
	return true
}

// EncodeRosterIndex emits the canonical plaintext index. Sealed key bytes
// are opaque, non-empty; exact algorithm/key authentication is a separate
// gate. This returns neither an encrypted Pack nor a membership proof.
func EncodeRosterIndex(entries []RosterRef, limit int) ([]byte, error) {
	if !validRosterIndex(entries) {
		return nil, artifact.ErrInvalid
	}
	return artifact.EncodeBounded(entries, limit)
}

func DecodeRosterIndex(wire []byte, limit int) ([]RosterRef, error) {
	var entries []RosterRef
	if err := artifact.DecodeBounded(wire, &entries, limit); err != nil {
		return nil, err
	}
	if !validRosterIndex(entries) {
		return nil, artifact.ErrInvalid
	}
	return entries, nil
}

// IndexedRosterCommitment checks the supplied plaintext index's exact page
// count, ascending first-person fences and all plaintext roster invariants,
// returning its membership digest. It cannot prove the supplied pages are
// the authenticated decryption of the index's named objects.
func IndexedRosterCommitment(entries []RosterRef, pages [][]byte, maxPageBytes, maxTotalBytes int) (MembershipDigest, error) {
	if !validRosterIndex(entries) || len(entries) != len(pages) {
		return MembershipDigest{}, artifact.ErrInvalid
	}
	digest, _, err := rosterCommitment(entries, pages, maxPageBytes, maxTotalBytes)
	return digest, err
}

// SuppliedRosterInventory is the global device/leaf set checked during
// canonical supplied roster decoding. It is not authentication or a
// membership decision: callers must independently verify decryption
// and signed membership commitment.
type SuppliedRosterInventory struct {
	digest  MembershipDigest
	devices map[DeviceID]bool
	leaves  map[uint64]bool
}

func (r *SuppliedRosterInventory) Digest() MembershipDigest  { return r.digest }
func (r *SuppliedRosterInventory) HasDevice(d DeviceID) bool { return r != nil && r.devices[d] }
func (r *SuppliedRosterInventory) HasLeaf(i uint64) bool     { return r != nil && r.leaves[i] }
func IndexedRosterCommitmentInventory(entries []RosterRef, pages [][]byte, maxPageBytes, maxTotalBytes int) (*SuppliedRosterInventory, error) {
	if !validRosterIndex(entries) || len(entries) != len(pages) {
		return nil, artifact.ErrInvalid
	}
	digest, v, err := rosterCommitment(entries, pages, maxPageBytes, maxTotalBytes)
	if err != nil {
		return nil, err
	}
	return &SuppliedRosterInventory{digest: digest, devices: v.devices, leaves: v.leaves}, nil
}
