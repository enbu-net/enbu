package nexttrust

import (
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// SuppliedRosterPage associates the exact referenced Pack wire with
// purported plaintext. There is no attestation of a decryption here.
type SuppliedRosterPage struct {
	PackWire  []byte
	Plaintext []byte
}

// UnauthenticatedRosterLayout checks exact outer Pack object refs and
// headers plus the supplied plaintext index/page shape and fences. The
// plaintext↔ciphertext relation is NOT verified. No consumer can treat
// this as authenticated membership, revocation, key access or pin state.
type UnauthenticatedRosterLayout struct {
	anchor *AnchorProof
	digest nextwire.MembershipDigest
}

func (p *UnauthenticatedRosterLayout) SuppliedCommitment() (nextwire.MembershipDigest, error) {
	if p == nil || !p.anchor.valid() {
		return nextwire.MembershipDigest{}, artifact.ErrInvalid
	}
	return p.digest, nil
}

func checkRosterPack(anchor *AnchorProof, expected nextwire.ObjectID, kind nextwire.ContentKind, wire []byte, limit int) error {
	pack, id, err := nextwire.DecodePack(wire, limit)
	if err != nil {
		return err
	}
	if id != expected {
		return ErrReference
	}
	if pack.Workspace != anchor.body.Workspace || pack.Scope != anchor.body.Scope || pack.Content != kind {
		return ErrLink
	}
	return nil
}

// CheckSuppliedRosterLayout binds the *opaque* index Pack to the signed
// Anchor, and page Pack IDs to the supplied plaintext index entries. It
// requires one supplied page per entry, in order, with matching fences
// and complete *supplied* roster shape. It intentionally has no
// decrypt/verify key callback or caller-supplied "authenticated" boolean.
// A future authenticated verifier must obtain the plaintext itself by
// validating decryption under the Anchor's actual data/page keys.
func CheckSuppliedRosterLayout(anchor *AnchorProof, indexPack, indexPlaintext []byte, pages []SuppliedRosterPage, maxPackBytes, maxIndexBytes, maxPageBytes, maxTotalBytes int) (*UnauthenticatedRosterLayout, error) {
	if !anchor.valid() {
		return nil, artifact.ErrInvalid
	}
	if err := checkRosterPack(anchor, anchor.body.Keys.Roster, nextwire.RosterIndex, indexPack, maxPackBytes); err != nil {
		return nil, err
	}
	entries, err := nextwire.DecodeRosterIndex(indexPlaintext, maxIndexBytes)
	if err != nil {
		return nil, err
	}
	if len(entries) != len(pages) {
		return nil, ErrReference
	}
	plaintext := make([][]byte, len(pages))
	for i, page := range pages {
		if err := checkRosterPack(anchor, entries[i].Page, nextwire.RosterPage, page.PackWire, maxPackBytes); err != nil {
			return nil, err
		}
		plaintext[i] = page.Plaintext
	}
	digest, err := nextwire.IndexedRosterCommitment(entries, plaintext, maxPageBytes, maxTotalBytes)
	if err != nil {
		return nil, err
	}
	return &UnauthenticatedRosterLayout{anchor: anchor, digest: digest}, nil
}
