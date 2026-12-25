package nexttrust

import (
	"bytes"
	"context"
	"crypto/hpke"
	"encoding/binary"

	agefile "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// These private shapes are used only by the one-leaf candidate fixture.
// They implement its actual canonical payload checks and HPKE/age open,
// not general-purpose key-tree/path-index codecs or recovery rules.
type candidateRootTree struct {
	_          struct{} `cbor:",toarray"`
	Generation uint64
	Level      uint64
	Seals      []candidateChildSeal
	MadeBy     nextwire.DeviceID
}
type candidateChildSeal struct {
	_     struct{} `cbor:",toarray"`
	Slot  uint64
	Child nextwire.ObjectID
	Enc   []byte
	CT    []byte
}
type candidateTreeLeaf struct {
	_      struct{} `cbor:",toarray"`
	Index  uint64
	Person nextwire.PersonID
	Public []byte
	Wraps  []candidateSeedWrap
	MadeBy nextwire.DeviceID
}
type candidateSeedWrap struct {
	_      struct{} `cbor:",toarray"`
	Device nextwire.DeviceID
	Wrap   []byte
}

func candidateSeat(ctx context.Context, reader *CandidateFixtureReader, t *candidateInitialTrust, b CandidateFixtureBudget) (uint64, error) {
	a := t.anchor
	indexWire, err := reader.Get(ctx, &t.anchorRoot, a.body.Keys.Seats, b.MaxPackBytes)
	if err != nil {
		return 0, err
	}
	index, err := checkExactPack(a, a.body.Keys.Seats, nextwire.SeatIndex, indexWire, b.MaxPackBytes)
	if err != nil {
		return 0, err
	}
	refs, err := nextwire.DecodeSeatIndex(index.Payload, b.Payload.MaxBytes)
	if err != nil {
		return 0, err
	}
	if len(refs) != 1 {
		return 0, ErrHandoverUnsupported
	}
	pageWire, err := reader.Get(ctx, &t.anchorRoot, refs[0].Page, b.MaxPackBytes)
	if err != nil {
		return 0, err
	}
	page, err := checkExactPack(a, refs[0].Page, nextwire.SeatPage, pageWire, b.MaxPackBytes)
	if err != nil {
		return 0, err
	}
	seats, err := nextwire.DecodeSeatPage(page.Payload, b.Payload.MaxBytes)
	if err != nil {
		return 0, err
	}
	if len(seats) != 1 {
		return 0, ErrHandoverUnsupported
	}
	seat, err := CheckSeatLookup(a, t.device, indexWire, pageWire, b.MaxPackBytes, b.Payload.MaxBytes)
	if err != nil {
		return 0, err
	}
	leaf, ok := seat.Leaf()
	if !ok {
		return 0, artifact.ErrAuthority
	}
	if leaf > 3 {
		return 0, ErrHandoverUnsupported
	}
	return leaf, nil
}

// A depth-one root has no internal node path pages. Check the actual
// signed index is precisely the empty canonical shape; larger paths
// remain intentionally unsupported by this fixture.
func candidateCheckEmptyPaths(ctx context.Context, reader *CandidateFixtureReader, t *candidateInitialTrust, b CandidateFixtureBudget) error {
	a := t.anchor
	pack, err := candidateFetchPack(ctx, reader, &t.anchorRoot, a, a.body.Keys.Paths, nextwire.PathIndex, b.MaxPackBytes)
	if err != nil {
		return err
	}
	var index struct {
		_     struct{} `cbor:",toarray"`
		Upper [][]*nextwire.ObjectID
		Pages []nextwire.ObjectID
	}
	if err := artifact.DecodeBounded(pack.Payload, &index, b.Payload.MaxBytes); err != nil {
		return err
	}
	if index.Upper == nil || index.Pages == nil || len(index.Upper) != 0 || len(index.Pages) != 0 {
		return ErrHandoverUnsupported
	}
	return nil
}

func candidateHPKEInfo(workspace nextwire.WorkspaceID, scope nextwire.ScopeID, generation, level, index, slot uint64) []byte {
	info := append([]byte("enbu.tree.v1"), workspace[:]...)
	info = append(info, scope[:]...)
	for _, n := range []uint64{generation, level, index, slot} {
		info = binary.BigEndian.AppendUint64(info, n)
	}
	return info
}

func candidateOpenRootSecret(ctx context.Context, reader *CandidateFixtureReader, t *candidateInitialTrust, identity *agefile.HybridIdentity, b CandidateFixtureBudget) ([]byte, nextwire.PersonID, error) {
	leafIndex, err := candidateSeat(ctx, reader, t, b)
	if err != nil {
		return nil, nextwire.PersonID{}, err
	}
	a := t.anchor
	rootPack, err := candidateFetchPack(ctx, reader, &t.anchorRoot, a, a.body.Keys.Tree, nextwire.TreeRoot, b.MaxPackBytes)
	if err != nil {
		return nil, nextwire.PersonID{}, err
	}
	var root candidateRootTree
	if err = artifact.DecodeBounded(rootPack.Payload, &root, b.Payload.MaxBytes); err != nil {
		return nil, nextwire.PersonID{}, err
	}
	if root.Generation != a.body.Keys.Generation || root.Level != 1 || len(root.Seals) != 1 || root.MadeBy != t.grant.body.Authority || root.Seals[0].Slot != leafIndex {
		return nil, nextwire.PersonID{}, ErrHandoverUnsupported
	}
	if err := candidateCheckEmptyPaths(ctx, reader, t, b); err != nil {
		return nil, nextwire.PersonID{}, err
	}
	seal := root.Seals[0]
	leafPack, err := candidateFetchPack(ctx, reader, &t.anchorRoot, a, seal.Child, nextwire.TreeLeaf, b.MaxPackBytes)
	if err != nil {
		return nil, nextwire.PersonID{}, err
	}
	var leaf candidateTreeLeaf
	if err = artifact.DecodeBounded(leafPack.Payload, &leaf, b.Payload.MaxBytes); err != nil {
		return nil, nextwire.PersonID{}, err
	}
	if leaf.Index != leafIndex || leaf.MadeBy != t.grant.body.Authority || len(leaf.Wraps) != 1 || leaf.Wraps[0].Device != t.device {
		return nil, nextwire.PersonID{}, ErrHandoverUnsupported
	}
	seed, err := age.Decrypt(leaf.Wraps[0].Wrap, identity)
	if err != nil {
		return nil, nextwire.PersonID{}, err
	}
	defer clear(seed)
	if len(seed) != 32 {
		return nil, nextwire.PersonID{}, artifact.ErrInvalid
	}
	priv, err := hpke.MLKEM768X25519().DeriveKeyPair(seed)
	if err != nil {
		return nil, nextwire.PersonID{}, err
	}
	if !bytes.Equal(priv.PublicKey().Bytes(), leaf.Public) {
		return nil, nextwire.PersonID{}, artifact.ErrAuthority
	}
	info := candidateHPKEInfo(a.body.Workspace, a.body.Scope, root.Generation, root.Level, 0, seal.Slot)
	recipient, err := hpke.NewRecipient(seal.Enc, priv, hpke.HKDFSHA384(), hpke.AES256GCM(), info)
	if err != nil {
		return nil, nextwire.PersonID{}, err
	}
	secret, err := recipient.Open(nil, seal.CT)
	if err != nil {
		return nil, nextwire.PersonID{}, err
	}
	if len(secret) != 32 {
		clear(secret)
		return nil, nextwire.PersonID{}, artifact.ErrInvalid
	}
	return secret, leaf.Person, nil
}
