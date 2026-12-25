// Package nexttrust checks isolated signature, threshold and link proofs for
// the next protocol. A proof is not a durable pin or an authorization to
// publish, delete or install a repository state.
package nexttrust

import (
	"errors"
	"math"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/signing"
)

var (
	ErrReference          = errors.New("next trust reference does not match supplied object")
	ErrLink               = errors.New("next trust proof has an invalid link")
	ErrThreshold          = errors.New("next trust proof has insufficient signatures")
	ErrSignatureList      = errors.New("next trust proof has an invalid signer list")
	ErrIdentityTransition = errors.New("next trust proof changes card identity or recovery role without changing signing key")
)

type rootSigner struct {
	card     nextwire.DeviceCard
	recovery bool
	keyID    signing.DeviceID
}

type signerSet map[nextwire.DeviceID]rootSigner

// RootProof verifies a Root's individual signatures, local threshold
// capacities and exact previous-object link. It does not prove carry/recovery
// state transitions or persist a pin. Recovery-only review is only classified.
type RootProof struct {
	ref          nextwire.RecordRef
	workspace    nextwire.WorkspaceID
	number       uint64
	threshold    uint64
	signers      signerSet
	grants       []nextwire.RecordRef
	previous     *RootProof
	recoveryOnly bool
	reviewOnPath bool
}

func (r *RootProof) valid() bool { return r != nil && r.signers != nil && r.threshold > 0 }

func (r *RootProof) Ref() nextwire.RecordRef         { return r.ref }
func (r *RootProof) Workspace() nextwire.WorkspaceID { return r.workspace }
func (r *RootProof) Number() uint64                  { return r.number }
func (r *RootProof) RecoveryOnly() bool              { return r.recoveryOnly }

// ReviewRequiredOnPath is sticky: this proof package cannot mark user
// review complete. A later device-signed update does not clear it.
func (r *RootProof) ReviewRequiredOnPath() bool { return r.reviewOnPath }

func checkedEnvelope(kind nextwire.StatementKind, expected nextwire.RecordRef, wire []byte, limit int) (*nextwire.TrustEnvelope, error) {
	envelope, err := nextwire.DecodeTrustEnvelope(kind, wire, limit)
	if err != nil {
		return nil, err
	}
	if envelope.Ref != expected {
		return nil, ErrReference
	}
	return envelope, nil
}

func collectRootSigners(root *nextwire.Root, limit int) (signerSet, error) {
	signers := make(signerSet, len(root.Signers))
	for i := range root.Signers {
		s := &root.Signers[i]
		_, id, err := nextwire.EncodeDeviceCard(s.Card.Key, s.Card.Recipient, limit)
		if err != nil {
			return nil, err
		}
		signers[id] = rootSigner{card: s.Card, recovery: s.Recovery, keyID: s.Card.Key.DeviceID()}
	}
	return signers, nil
}

// A Root proof always starts at an exactly expected genesis and is
// extended one exact predecessor at a time. On a Root update only, check
// the complete supplied ancestry for known normalized keys. A key may
// reappear with the same card/role; changed-card/role continuity is not
// yet decided. Cost is one scan of the historical Root signing rosters
// plus the incoming roster, never a per-Grant or per-Anchor scan.
func checkIdentityHistory(previous *RootProof, next signerSet) error {
	type identity struct {
		card     nextwire.DeviceID
		recovery bool
	}
	byKey := make(map[signing.DeviceID]identity, len(next))
	for id, s := range next {
		byKey[s.keyID] = identity{card: id, recovery: s.recovery}
	}
	for r := previous; r != nil; r = r.previous {
		for id, s := range r.signers {
			if n, present := byKey[s.keyID]; present && (n.card != id || n.recovery != s.recovery) {
				return ErrIdentityTransition
			}
		}
	}
	return nil
}

type signatureCount struct {
	old, next             uint64
	oldDevice, nextDevice bool
}

// The strict signature-list proposal verifies every supplied signature,
// rejects unknown/duplicate eligible keys, and counts a shared exact card
// once against each independent old/new threshold.
func countSignatures(envelope *nextwire.TrustEnvelope, old, next signerSet) (signatureCount, error) {
	seen := make(map[signing.DeviceID]bool, len(envelope.Signatures))
	var count signatureCount
	for i := range envelope.Signatures {
		sig := envelope.Signatures[i]
		a, oldOK := old[sig.Signer]
		b, nextOK := next[sig.Signer]
		s := a
		if !oldOK {
			if !nextOK {
				return signatureCount{}, ErrSignatureList
			}
			s = b
		}
		if seen[s.keyID] {
			return signatureCount{}, ErrSignatureList
		}
		seen[s.keyID] = true
		if err := envelope.Verifier.Verify(sig, &s.card); err != nil {
			return signatureCount{}, err
		}
		if oldOK {
			count.old++
			count.oldDevice = count.oldDevice || !a.recovery
		}
		if nextOK {
			count.next++
			count.nextDevice = count.nextDevice || !b.recovery
		}
	}
	return count, nil
}

// CheckGenesis validates the externally supplied exact genesis reference
// and its own threshold. The workspace is derived from the statement ID.
// This does not obtain or approve the external genesis trust reference.
func CheckGenesis(expected nextwire.RecordRef, wire []byte, limit int) (*RootProof, error) {
	envelope, err := checkedEnvelope(nextwire.RootStatement, expected, wire, limit)
	if err != nil {
		return nil, err
	}
	root, _, err := nextwire.DecodeRootBody(envelope.Body, limit)
	if err != nil {
		return nil, err
	}
	if root.Number != 0 {
		return nil, ErrLink
	}
	signers, err := collectRootSigners(root, limit)
	if err != nil {
		return nil, err
	}
	count, err := countSignatures(envelope, nil, signers)
	if err != nil {
		return nil, err
	}
	if count.next < root.Threshold {
		return nil, ErrThreshold
	}
	var workspace nextwire.WorkspaceID
	copy(workspace[:], expected.Statement[:len(workspace)])
	return &RootProof{ref: expected, workspace: workspace, threshold: root.Threshold, signers: signers, grants: root.Grants,
		recoveryOnly: !count.nextDevice, reviewOnPath: !count.nextDevice}, nil
}

// CheckRootUpdate verifies independent old and new thresholds against the
// exactly referenced prior proof. A valid alternative signed representation
// of the prior statement may be supplied, but its linked object must match.
func CheckRootUpdate(previous *RootProof, expected nextwire.RecordRef, wire []byte, limit int) (*RootProof, error) {
	if !previous.valid() {
		return nil, artifact.ErrInvalid
	}
	envelope, err := checkedEnvelope(nextwire.RootStatement, expected, wire, limit)
	if err != nil {
		return nil, err
	}
	root, _, err := nextwire.DecodeRootBody(envelope.Body, limit)
	if err != nil {
		return nil, err
	}
	if root.Previous == nil || *root.Previous != previous.ref {
		return nil, ErrReference
	}
	if root.Workspace == nil || *root.Workspace != previous.workspace ||
		previous.number == math.MaxUint64 || root.Number != previous.number+1 {
		return nil, ErrLink
	}
	signers, err := collectRootSigners(root, limit)
	if err != nil {
		return nil, err
	}
	if err := checkIdentityHistory(previous, signers); err != nil {
		return nil, err
	}
	count, err := countSignatures(envelope, previous.signers, signers)
	if err != nil {
		return nil, err
	}
	if count.old < previous.threshold || count.next < root.Threshold {
		return nil, ErrThreshold
	}
	return &RootProof{ref: expected, workspace: previous.workspace, number: root.Number, threshold: root.Threshold,
		signers: signers, grants: root.Grants, previous: previous, recoveryOnly: !count.oldDevice,
		reviewOnPath: previous.reviewOnPath || !count.oldDevice}, nil
}

// RootSiblingFork recognizes a fork only between checked sibling Root
// statements. Two valid envelopes of the same statement are not a fork.
func RootSiblingFork(a, b *RootProof) bool {
	return a.valid() && b.valid() && a.previous != nil && b.previous != nil && a.workspace == b.workspace &&
		a.number == b.number && a.previous.ref.Statement == b.previous.ref.Statement && a.ref.Statement != b.ref.Statement
}
