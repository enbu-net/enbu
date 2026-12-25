package nexttrust

import (
	"bytes"
	"crypto/hpke"
	"crypto/rand"
	"slices"

	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

type candidateLeafDevice struct {
	id   nextwire.DeviceID
	card *nextwire.DeviceCard
}

// Prepare a fresh person leaf seed wrapped independently to every
// explicitly selected current device. Existing author/role verification
// must establish those identities separately; this is a tree-layer
// primitive, not a caller-supplied roster authorization.
func candidateAuthorMultiDeviceLeaf(a *nextwire.Anchor, person nextwire.PersonID, slot uint64, devices []candidateLeafDevice, authority nextwire.DeviceID, b CandidateFixtureBudget) ([]byte, nextwire.ObjectID, hpke.PublicKey, error) {
	if a == nil || len(devices) == 0 {
		return nil, nextwire.ObjectID{}, nil, artifact.ErrInvalid
	}
	if len(devices) > b.Payload.MaxItems {
		return nil, nextwire.ObjectID{}, nil, nextwire.ErrPayloadBudget
	}
	cards := slices.Clone(devices)
	slices.SortFunc(cards, func(a, c candidateLeafDevice) int { return bytes.Compare(a.id[:], c.id[:]) })
	seed := make([]byte, 32)
	if _, err := rand.Read(seed); err != nil {
		return nil, nextwire.ObjectID{}, nil, err
	}
	defer clear(seed)
	priv, err := hpke.MLKEM768X25519().DeriveKeyPair(seed)
	if err != nil {
		return nil, nextwire.ObjectID{}, nil, err
	}
	wraps := make([]candidateSeedWrap, 0, len(cards))
	for i := range cards {
		d := &cards[i]
		if d.card == nil || i > 0 && cards[i-1].id == d.id {
			return nil, nextwire.ObjectID{}, nil, artifact.ErrInvalid
		}
		_, id, err := nextwire.EncodeDeviceCard(d.card.Key, d.card.Recipient, b.MaxRecordBytes)
		if err != nil || id != d.id {
			return nil, nextwire.ObjectID{}, nil, ErrReference
		}
		wrap, err := age.EncryptForPublicKeys(seed, []string{d.card.Recipient})
		if err != nil {
			return nil, nextwire.ObjectID{}, nil, err
		}
		wraps = append(wraps, candidateSeedWrap{Device: d.id, Wrap: wrap})
	}
	pub := priv.PublicKey()
	plain, err := artifact.EncodeBounded(&candidateTreeLeaf{Index: slot, Person: person, Public: pub.Bytes(), Wraps: wraps, MadeBy: authority}, b.Payload.MaxBytes)
	if err != nil {
		return nil, nextwire.ObjectID{}, nil, err
	}
	raw, id, err := nextwire.EncodePack(a.Workspace, a.Scope, nextwire.TreeLeaf, plain, b.MaxPackBytes)
	return raw, id, pub, err
}
func candidateCheckReplacementLeaf(edit *candidateTreePathEdit, old *candidateTreeLeaf, b CandidateFixtureBudget) error {
	if old == nil || edit == nil || edit.add == nil || edit.add.id == edit.remove {
		return ErrCandidateMembershipTransition
	}
	p, _, err := nextwire.DecodePack(edit.leafWire, b.MaxPackBytes)
	if err != nil {
		return err
	}
	var next candidateTreeLeaf
	if err = artifact.DecodeBounded(p.Payload, &next, b.Payload.MaxBytes); err != nil {
		return err
	}
	if next.Index != old.Index || next.Person != old.Person || bytes.Equal(next.Public, old.Public) {
		return ErrCandidateMembershipTransition
	}
	return nil
}
