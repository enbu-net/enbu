package nexttrust

import (
	"crypto/sha256"
	"errors"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

var ErrSnapshotAuditMismatch = errors.New("supplied Snapshot does not match signed audit digest under supplied key")

// SuppliedSnapshotEvidence checks the exact opaque Pack reference and
// header, canonical supplied plaintext and the signed audit digest under
// a supplied scope key. It does not prove authenticated decryption, key
// provenance, material availability or a selected durable pin.
type SuppliedSnapshotEvidence struct {
	anchor     *AnchorProof
	candidates []nextwire.SnapshotCandidate
}

func (s *SuppliedSnapshotEvidence) valid() bool {
	return s != nil && s.anchor.valid() && s.candidates != nil
}

func CheckSuppliedSnapshot(anchor *AnchorProof, pack, plaintext, scopeKey []byte, maxPackBytes int, budget nextwire.PayloadBudget) (*SuppliedSnapshotEvidence, error) {
	if !anchor.valid() {
		return nil, artifact.ErrInvalid
	}
	if len(pack) > maxPackBytes {
		return nil, nextwire.ErrPayloadBudget
	}
	if _, err := checkExactPack(anchor, anchor.body.Snapshot, nextwire.Snapshot, pack, maxPackBytes); err != nil {
		return nil, err
	}
	candidates, err := nextwire.DecodeSnapshot(plaintext, budget)
	if err != nil {
		return nil, err
	}
	digest, err := nextwire.SuppliedSnapshotDigest(candidates, anchor.body.Scope, scopeKey, budget)
	if err != nil {
		return nil, err
	}
	if digest != anchor.body.SnapshotDigest {
		return nil, ErrSnapshotAuditMismatch
	}
	return &SuppliedSnapshotEvidence{anchor: anchor, candidates: candidates}, nil
}

// SuppliedCommitEvidence verifies a specific signed Commit's author-card
// signature and exact Anchor/object references and independently validates
// supplied Changes plaintext. Neither cryptographic eligibility to write
// under that Anchor nor actual decryption of the Changes Pack is proved.
// It must never be treated as an authorized Commit or durable receipt.
type SuppliedCommitEvidence struct {
	anchor          *AnchorProof
	ref             nextwire.RecordRef
	author          nextwire.DeviceID
	changes         *nextwire.ChangesPayload
	plaintextDigest [32]byte
}

func (c *SuppliedCommitEvidence) valid() bool {
	return c != nil && c.anchor.valid() && c.changes != nil
}

func CheckSuppliedCommit(anchor *AnchorProof, expected nextwire.RecordRef, commitWire, cardWire, pack, plaintext []byte, maxRecordBytes, maxPackBytes int, budget nextwire.PayloadBudget) (*SuppliedCommitEvidence, error) {
	if !anchor.valid() {
		return nil, artifact.ErrInvalid
	}
	if len(commitWire) > maxRecordBytes || len(cardWire) > maxRecordBytes || len(pack) > maxPackBytes {
		return nil, nextwire.ErrPayloadBudget
	}
	commit, err := nextwire.DecodeCommit(commitWire, maxRecordBytes)
	if err != nil {
		return nil, err
	}
	if commit.Ref != expected || commit.Commit.Anchor != anchor.ref {
		return nil, ErrReference
	}
	if commit.Commit.Workspace != anchor.body.Workspace || commit.Commit.Scope != anchor.body.Scope {
		return nil, ErrLink
	}
	card, _, err := nextwire.DecodeDeviceCard(cardWire, maxRecordBytes)
	if err != nil {
		return nil, err
	}
	if err = nextwire.VerifyStatementSignature(nextwire.CommitStatement, commit.Body, commit.Signature, card, maxRecordBytes); err != nil {
		return nil, err
	}
	if _, err = checkExactPack(anchor, commit.Commit.Changes, nextwire.Changes, pack, maxPackBytes); err != nil {
		return nil, err
	}
	changes, err := nextwire.DecodeChangesPayload(plaintext, budget)
	if err != nil {
		return nil, err
	}
	if changes.ObservedAnchor != anchor.ref {
		return nil, ErrReference
	}
	if origin := changes.Origin; origin != nil && origin.Reviewed && origin.Author != commit.Commit.Author {
		return nil, artifact.ErrAuthority
	}
	return &SuppliedCommitEvidence{anchor: anchor, ref: expected, author: commit.Commit.Author, changes: changes, plaintextDigest: sha256.Sum256(plaintext)}, nil
}
