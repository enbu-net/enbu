package nexttrust

import (
	"bytes"
	"context"
	"crypto/hkdf"
	"crypto/hpke"
	"crypto/rand"
	"crypto/sha512"
	"encoding/binary"
	"slices"

	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/internal/nextcandidate"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func candidateAuthorAdmissionControl(ctx context.Context, reader candidateObjectReader, ready *candidateAdmissionAuthorBase, member *nextwire.RosterPerson, cut *nextwire.Anchor, secret, key []byte, b CandidateFixtureBudget) ([][]byte, error) {
	roster, err := candidateAuthorAdmissionRoster(ready.people, member, cut, key, b)
	if err != nil {
		return nil, err
	}
	tree, err := candidateAuthorAdmissionTree(ctx, reader, ready, member, cut, secret, b)
	if err != nil {
		return nil, err
	}
	seats, err := candidateAuthorAdmissionSeats(ready.base.scope.trust.device, ready.join.Device, cut, b)
	if err != nil {
		return nil, err
	}
	out := [][]byte{ready.cardWire}
	out = append(out, roster...)
	out = append(out, tree...)
	return append(out, seats...), nil
}
func candidateAuthorAdmissionRoster(before []nextwire.RosterPerson, member *nextwire.RosterPerson, cut *nextwire.Anchor, key []byte, b CandidateFixtureBudget) ([][]byte, error) {
	people := append(slices.Clone(before), *member)
	return candidateAuthorMembershipRoster(people, cut, key, b)
}
func candidateAuthorMembershipRoster(people []nextwire.RosterPerson, cut *nextwire.Anchor, key []byte, b CandidateFixtureBudget) ([][]byte, error) {
	slices.SortFunc(people, func(a, c nextwire.RosterPerson) int { return bytes.Compare(a.ID[:], c.ID[:]) })
	plain, err := nextwire.EncodeRosterPage(people, b.Payload.MaxBytes)
	if err != nil {
		return nil, err
	}
	defer clear(plain)
	pageKey := make([]byte, 32)
	if _, err := rand.Read(pageKey); err != nil {
		return nil, err
	}
	defer clear(pageKey)
	page, id, err := nextcandidate.SealPack(cut.Workspace, cut.Scope, nextwire.RosterPage, pageKey, plain, b.Payload.MaxBytes, b.MaxPackBytes)
	if err != nil {
		return nil, err
	}
	wrapped, err := candidateWrapAdmissionPage(key, pageKey, cut, id)
	if err != nil {
		return nil, err
	}
	indexPlain, err := nextwire.EncodeRosterIndex([]nextwire.RosterRef{{First: people[0].ID, Page: id, Key: wrapped}}, b.Payload.MaxBytes)
	if err != nil {
		return nil, err
	}
	defer clear(indexPlain)
	index, ref, err := nextcandidate.SealPack(cut.Workspace, cut.Scope, nextwire.RosterIndex, key, indexPlain, b.Payload.MaxBytes, b.MaxPackBytes)
	if err != nil {
		return nil, err
	}
	cut.Keys.Roster = ref
	return [][]byte{page, index}, nil
}
func candidateWrapAdmissionPage(scopeKey, pageKey []byte, cut *nextwire.Anchor, id nextwire.ObjectID) ([]byte, error) {
	context := append([]byte{}, cut.Workspace[:]...)
	context = append(context, cut.Scope[:]...)
	context = binary.BigEndian.AppendUint64(context, cut.Keys.Generation)
	info := append([]byte("enbu.roster.wrap.xchacha.v1"), context...)
	key, err := hkdf.Key(sha512.New384, scopeKey, nil, string(info), 32)
	if err != nil {
		return nil, err
	}
	defer clear(key)
	aad := append([]byte("enbu.roster.v1"), context...)
	aad = append(aad, id[:]...)
	return nextcandidate.SealX(key, pageKey, aad)
}
func candidateAuthorAdmissionTree(ctx context.Context, reader candidateObjectReader, ready *candidateAdmissionAuthorBase, member *nextwire.RosterPerson, cut *nextwire.Anchor, secret []byte, b CandidateFixtureBudget) ([][]byte, error) {
	old := ready.base.scope
	t := old.trust
	found, err := candidateFindLeaf(ctx, reader, t, old.root, t.device, b)
	if err != nil {
		return nil, err
	}
	if len(found.path) != 1 || found.leaf.Index != 0 {
		return nil, ErrHandoverUnsupported
	}
	oldID := found.path[0].seal.Child
	oldLeaf, err := reader.Get(ctx, &t.anchorRoot, oldID, b.MaxPackBytes)
	if err != nil {
		return nil, err
	}
	oldPublic, err := hpke.MLKEM768X25519().NewPublicKey(found.leaf.Public)
	if err != nil {
		return nil, err
	}
	newLeaf, newID, newPublic, err := candidateAuthorNewLeaf(cut, member, &ready.join.Request.Card, t.device, ready.join.Device, b)
	if err != nil {
		return nil, err
	}
	oldSeal, err := candidateAuthorReaderSeal(cut, 0, oldID, oldPublic, secret)
	if err != nil {
		return nil, err
	}
	newSeal, err := candidateAuthorReaderSeal(cut, 1, newID, newPublic, secret)
	if err != nil {
		return nil, err
	}
	treePlain, err := artifact.EncodeBounded(&candidateRootTree{Generation: 2, Level: 1, Seals: []candidateChildSeal{oldSeal, newSeal}, MadeBy: t.device}, b.Payload.MaxBytes)
	if err != nil {
		return nil, err
	}
	tree, treeID, err := nextwire.EncodePack(cut.Workspace, cut.Scope, nextwire.TreeRoot, treePlain, b.MaxPackBytes)
	if err != nil {
		return nil, err
	}
	cut.Keys.Tree = treeID
	pathsID := t.anchor.body.Keys.Paths
	paths, err := reader.Get(ctx, &t.anchorRoot, pathsID, b.MaxPackBytes)
	if err != nil {
		return nil, err
	}
	cut.Keys.Paths = pathsID
	// Local root mapping requires exact independently readable copies.
	// The unchanged old leaf/path stay byte-identical; optimized owner
	// routing and retirement are separate from this authoring fixture.
	return [][]byte{oldLeaf, newLeaf, tree, paths}, nil
}
func candidateAuthorNewLeaf(cut *nextwire.Anchor, member *nextwire.RosterPerson, card *nextwire.DeviceCard, authority, device nextwire.DeviceID, b CandidateFixtureBudget) ([]byte, nextwire.ObjectID, hpke.PublicKey, error) {
	if member == nil || member.Leaf == nil || *member.Leaf > 3 {
		return nil, nextwire.ObjectID{}, nil, artifact.ErrInvalid
	}
	seed := make([]byte, 32)
	if _, err := rand.Read(seed); err != nil {
		return nil, nextwire.ObjectID{}, nil, err
	}
	defer clear(seed)
	priv, err := hpke.MLKEM768X25519().DeriveKeyPair(seed)
	if err != nil {
		return nil, nextwire.ObjectID{}, nil, err
	}
	wrap, err := age.EncryptForPublicKeys(seed, []string{card.Recipient})
	if err != nil {
		return nil, nextwire.ObjectID{}, nil, err
	}
	pub := priv.PublicKey()
	plain, err := artifact.EncodeBounded(&candidateTreeLeaf{Index: *member.Leaf, Person: member.ID, Public: pub.Bytes(), Wraps: []candidateSeedWrap{{Device: device, Wrap: wrap}}, MadeBy: authority}, b.Payload.MaxBytes)
	if err != nil {
		return nil, nextwire.ObjectID{}, nil, err
	}
	wire, id, err := nextwire.EncodePack(cut.Workspace, cut.Scope, nextwire.TreeLeaf, plain, b.MaxPackBytes)
	return wire, id, pub, err
}
func candidateAuthorReaderSeal(cut *nextwire.Anchor, slot uint64, id nextwire.ObjectID, pub hpke.PublicKey, secret []byte) (candidateChildSeal, error) {
	info := candidateHPKEInfo(cut.Workspace, cut.Scope, cut.Keys.Generation, 1, 0, slot)
	enc, sender, err := hpke.NewSender(pub, hpke.HKDFSHA384(), hpke.AES256GCM(), info)
	if err != nil {
		return candidateChildSeal{}, err
	}
	ct, err := sender.Seal(nil, secret)
	return candidateChildSeal{Slot: slot, Child: id, Enc: enc, CT: ct}, err
}
func candidateAuthorAdmissionSeats(old, newDevice nextwire.DeviceID, cut *nextwire.Anchor, b CandidateFixtureBudget) ([][]byte, error) {
	a, c := uint64(0), uint64(1)
	seats := []nextwire.Seat{{Device: old, Leaf: &a}, {Device: newDevice, Leaf: &c}}
	slices.SortFunc(seats, func(a, c nextwire.Seat) int { return bytes.Compare(a.Device[:], c.Device[:]) })
	plain, err := nextwire.EncodeSeatPage(seats, b.Payload.MaxBytes)
	if err != nil {
		return nil, err
	}
	page, id, err := nextwire.EncodePack(cut.Workspace, cut.Scope, nextwire.SeatPage, plain, b.MaxPackBytes)
	if err != nil {
		return nil, err
	}
	indexPlain, err := nextwire.EncodeSeatIndex([]nextwire.SeatRef{{First: nextwire.DeviceSeatFence(seats[0].Device), Page: id}}, b.Payload.MaxBytes)
	if err != nil {
		return nil, err
	}
	index, ref, err := nextwire.EncodePack(cut.Workspace, cut.Scope, nextwire.SeatIndex, indexPlain, b.MaxPackBytes)
	if err != nil {
		return nil, err
	}
	cut.Keys.Seats = ref
	return [][]byte{page, index}, nil
}
