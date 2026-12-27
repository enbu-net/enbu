package nextwire

import (
	"bytes"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/sha256"

	"github.com/enbu-net/enbu/pkg/artifact"
)

type SnapshotCandidate struct {
	Version  VersionID
	Value    *ArtifactValue // nil is a tombstone
	Author   DeviceID
	Previous *PreviousCandidate
}

type PreviousCandidate struct {
	Version VersionID
	Value   ArtifactValue
}

type snapshotCandidateWire struct {
	_        struct{} `cbor:",toarray"`
	Version  VersionID
	Value    *artifactValueWire
	Author   DeviceID
	Previous *previousCandidateWire
}

type previousCandidateWire struct {
	_       struct{} `cbor:",toarray"`
	Version VersionID
	Value   *artifactValueWire
}

func compareVersion(a, b VersionID) int {
	if cmp := bytes.Compare(a.Artifact[:], b.Artifact[:]); cmp != 0 {
		return cmp
	}
	return bytes.Compare(a.Commit[:], b.Commit[:])
}

func checkSnapshot(candidates []SnapshotCandidate, budget PayloadBudget) error {
	if candidates == nil {
		return artifact.ErrInvalid
	}
	c := newPayloadCounter(budget)
	if !c.takeItems(len(candidates)) || !c.takeFixedBytes(len(candidates), 80) {
		return ErrPayloadBudget
	}
	for i := range candidates {
		v := &candidates[i]
		if i > 0 && compareVersion(candidates[i-1].Version, v.Version) >= 0 {
			return artifact.ErrInvalid
		}
		if err := checkCandidateValue(v, c); err != nil {
			return err
		}
	}
	return nil
}

// keepsMergeBase reports whether the candidate's artifact is text or dotenv.
// The candidate's own value says so, since an edit may change the merge
// kind; a tombstone has none, so the version it replaced says it.
func (v *SnapshotCandidate) keepsMergeBase() bool {
	value := v.Value
	if value == nil {
		value = &v.Previous.Value
	}
	return value.Metadata.Merge == MergeText || value.Metadata.Merge == MergeDotenv
}

func checkCandidateValue(v *SnapshotCandidate, c *payloadCounter) error {
	if v.Value != nil {
		if err := v.Value.check(c); err != nil {
			return err
		}
	}
	if p := v.Previous; p != nil {
		if p.Version.Artifact != v.Version.Artifact || p.Version == v.Version || !v.keepsMergeBase() {
			return artifact.ErrInvalid
		}
		if !c.takeItems(1) || !c.takeBytes(48) {
			return ErrPayloadBudget
		}
		return p.Value.check(c)
	}
	return nil
}

// EncodeSnapshot emits the deterministic current candidate set, ordered
// by artifact ID then Commit statement ID per the draft. Concurrent
// candidates (including tombstones) for one artifact are retained. No
// previous history, coverage or deletion plan is inferred from this set.
func EncodeSnapshot(candidates []SnapshotCandidate, budget PayloadBudget) ([]byte, error) {
	return encodeSnapshot(candidates, budget, false)
}

func encodeSnapshot(candidates []SnapshotCandidate, budget PayloadBudget, audit bool) ([]byte, error) {
	if err := checkSnapshot(candidates, budget); err != nil {
		return nil, err
	}
	wire := make([]snapshotCandidateWire, len(candidates))
	for i := range candidates {
		c := &candidates[i]
		var v *artifactValueWire
		if c.Value != nil {
			var err error
			v, err = encodeSnapshotValue(c.Value, budget, audit)
			if err != nil {
				return nil, err
			}
		}
		wire[i] = snapshotCandidateWire{Version: c.Version, Value: v, Author: c.Author}
		if c.Previous != nil {
			p, err := encodeSnapshotValue(&c.Previous.Value, budget, audit)
			if err != nil {
				return nil, err
			}
			wire[i].Previous = &previousCandidateWire{Version: c.Previous.Version, Value: p}
		}
	}
	out, err := artifact.EncodeBounded(wire, budget.MaxBytes)
	if err != nil {
		return nil, ErrPayloadBudget
	}
	return out, nil
}

func DecodeSnapshot(wire []byte, budget PayloadBudget) ([]SnapshotCandidate, error) {
	var shape []snapshotCandidateWire
	if err := decodeBudgetedPayload(wire, &shape, budget, len(wire)); err != nil {
		return nil, err
	}
	if shape == nil {
		return nil, artifact.ErrInvalid
	}
	if len(shape) > budget.MaxItems {
		return nil, ErrPayloadBudget
	}
	out := make([]SnapshotCandidate, len(shape))
	for i := range shape {
		c := &shape[i]
		var v *ArtifactValue
		if c.Value != nil {
			var err error
			v, err = decodeArtifactValue(c.Value, budget)
			if err != nil {
				return nil, err
			}
		}
		out[i] = SnapshotCandidate{Version: c.Version, Value: v, Author: c.Author}
		if c.Previous != nil {
			p, err := decodeArtifactValue(c.Previous.Value, budget)
			if err != nil {
				return nil, err
			}
			out[i].Previous = &PreviousCandidate{Version: c.Previous.Version, Value: *p}
		}
	}
	if err := checkSnapshot(out, budget); err != nil {
		return nil, err
	}
	return out, nil
}

// SnapshotAuditView uses the draft's exact deterministic audit projection:
// replace every blob (including a retained merge base) by [size,sha256],
// leaving inline material, metadata, candidate ordering and tombstones
// unchanged. Thus key/chunk refresh leaves the audit identity stable.
func SnapshotAuditView(candidates []SnapshotCandidate, budget PayloadBudget) ([]byte, error) {
	return encodeSnapshot(candidates, budget, true)
}

func encodeSnapshotValue(v *ArtifactValue, budget PayloadBudget, audit bool) (*artifactValueWire, error) {
	if v == nil {
		return nil, artifact.ErrInvalid
	}
	if !audit || v.Material.Blob == nil {
		return encodeArtifactValue(v, budget)
	}
	b := v.Material.Blob
	raw, err := artifact.EncodeBounded([]any{b.Size, b.SHA256}, budget.MaxBytes)
	if err != nil {
		return nil, ErrPayloadBudget
	}
	return &artifactValueWire{Metadata: v.Metadata, Material: raw}, nil
}

// SuppliedSnapshotDigest computes the already specified HMAC projection
// under a supplied scope-data-key byte string. Key provenance, decryption,
// coverage replay and pin acceptance are separate. This is not proof of
// authenticated Snapshot or access to actual current workspace material.
func SuppliedSnapshotDigest(candidates []SnapshotCandidate, scope ScopeID, scopeDataKey []byte, budget PayloadBudget) (SnapshotDigest, error) {
	if len(scopeDataKey) == 0 {
		return SnapshotDigest{}, artifact.ErrInvalid
	}
	view, err := SnapshotAuditView(candidates, budget)
	if err != nil {
		return SnapshotDigest{}, err
	}
	key, err := hkdf.Key(sha256.New, scopeDataKey, scope[:], "enbu.snapshot.digest.v1", len(SnapshotDigest{}))
	if err != nil {
		return SnapshotDigest{}, err
	}
	defer clear(key)
	h := hmac.New(sha256.New, key)
	_, _ = h.Write(view)
	var digest SnapshotDigest
	copy(digest[:], h.Sum(nil))
	return digest, nil
}
