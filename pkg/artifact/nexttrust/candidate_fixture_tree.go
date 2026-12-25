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

// These private shapes are used only by the depth-one candidate fixture.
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

func candidateSeat(ctx context.Context, reader *CandidateFixtureReader, t *candidateInitialTrust, device nextwire.DeviceID, b CandidateFixtureBudget) (uint64, error) {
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
	i, ok := nextwire.FindSeatPage(refs, device)
	if !ok {
		return 0, artifact.ErrAuthority
	}
	pageWire, err := reader.Get(ctx, &t.anchorRoot, refs[i].Page, b.MaxPackBytes)
	if err != nil {
		return 0, err
	}
	seat, err := CheckSeatLookup(a, device, indexWire, pageWire, b.MaxPackBytes, b.Payload.MaxBytes)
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

func candidateReadTree(ctx context.Context, reader *CandidateFixtureReader, t *candidateInitialTrust, b CandidateFixtureBudget) (*candidateRootTree, error) {
	a := t.anchor
	pack, err := candidateFetchPack(ctx, reader, &t.anchorRoot, a, a.body.Keys.Tree, nextwire.TreeRoot, b.MaxPackBytes)
	if err != nil {
		return nil, err
	}
	var root candidateRootTree
	if err = artifact.DecodeBounded(pack.Payload, &root, b.Payload.MaxBytes); err != nil {
		return nil, err
	}
	if root.Generation != a.body.Keys.Generation || root.Level != 1 || len(root.Seals) == 0 || len(root.Seals) > 4 || root.MadeBy != t.grant.body.Authority {
		return nil, ErrHandoverUnsupported
	}
	var slots uint8
	for i := range root.Seals {
		slot := root.Seals[i].Slot
		if slot > 3 || slots&(1<<slot) != 0 {
			return nil, artifact.ErrInvalid
		}
		slots |= 1 << slot
	}
	if err := candidateCheckEmptyPaths(ctx, reader, t, b); err != nil {
		return nil, err
	}
	return &root, nil
}

type candidateLocatedLeaf struct {
	leaf *candidateTreeLeaf
	seal *candidateChildSeal
	wrap []byte
}

func candidateFindLeaf(ctx context.Context, reader *CandidateFixtureReader, t *candidateInitialTrust, root *candidateRootTree, device nextwire.DeviceID, b CandidateFixtureBudget) (*candidateLocatedLeaf, error) {
	i, err := candidateSeat(ctx, reader, t, device, b)
	if err != nil {
		return nil, err
	}
	for j := range root.Seals {
		seal := &root.Seals[j]
		if seal.Slot == i {
			return candidateReadLeaf(ctx, reader, t, seal, device, b)
		}
	}
	return nil, ErrReference
}
func candidateReadLeaf(ctx context.Context, reader *CandidateFixtureReader, t *candidateInitialTrust, seal *candidateChildSeal, device nextwire.DeviceID, b CandidateFixtureBudget) (*candidateLocatedLeaf, error) {
	a := t.anchor
	pack, err := candidateFetchPack(ctx, reader, &t.anchorRoot, a, seal.Child, nextwire.TreeLeaf, b.MaxPackBytes)
	if err != nil {
		return nil, err
	}
	var leaf candidateTreeLeaf
	if err = artifact.DecodeBounded(pack.Payload, &leaf, b.Payload.MaxBytes); err != nil {
		return nil, err
	}
	if leaf.Index != seal.Slot || leaf.MadeBy != t.grant.body.Authority || len(leaf.Wraps) == 0 || len(leaf.Public) == 0 {
		return nil, ErrLink
	}
	seen := make(map[nextwire.DeviceID]bool, len(leaf.Wraps))
	var wrap []byte
	for i := range leaf.Wraps {
		w := &leaf.Wraps[i]
		if seen[w.Device] || len(w.Wrap) == 0 {
			return nil, artifact.ErrInvalid
		}
		seen[w.Device] = true
		if w.Device == device {
			wrap = w.Wrap
		}
	}
	if wrap == nil {
		return nil, artifact.ErrAuthority
	}
	return &candidateLocatedLeaf{leaf: &leaf, seal: seal, wrap: wrap}, nil
}
func candidateOpenRootSecret(t *candidateInitialTrust, root *candidateRootTree, found *candidateLocatedLeaf, identity *agefile.HybridIdentity) ([]byte, error) {
	seed, err := age.Decrypt(found.wrap, identity)
	if err != nil {
		return nil, err
	}
	defer clear(seed)
	if len(seed) != 32 {
		return nil, artifact.ErrInvalid
	}
	priv, err := hpke.MLKEM768X25519().DeriveKeyPair(seed)
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(priv.PublicKey().Bytes(), found.leaf.Public) {
		return nil, artifact.ErrAuthority
	}
	a := t.anchor
	info := candidateHPKEInfo(a.body.Workspace, a.body.Scope, root.Generation, root.Level, 0, found.seal.Slot)
	recipient, err := hpke.NewRecipient(found.seal.Enc, priv, hpke.HKDFSHA384(), hpke.AES256GCM(), info)
	if err != nil {
		return nil, err
	}
	secret, err := recipient.Open(nil, found.seal.CT)
	if err != nil {
		return nil, err
	}
	if len(secret) != 32 {
		clear(secret)
		return nil, artifact.ErrInvalid
	}
	return secret, nil
}
