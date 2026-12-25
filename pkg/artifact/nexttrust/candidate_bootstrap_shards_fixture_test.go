package nexttrust

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
)

const bootstrapShardDomain = "enbu.next.bootstrap-shards.candidate.v1"
const bootstrapShardDirectoryOrdinal = 255

type candidateBootstrapShardRef struct {
	_       struct{} `cbor:",toarray"`
	Ordinal uint8
	Binding CandidateOCIRootBinding
	Count   uint64
}
type candidateBootstrapShardDirectory struct {
	_       struct{} `cbor:",toarray"`
	Logical CandidateFixtureLocator
	Groups  uint8
	Refs    []candidateBootstrapShardRef
}
type candidateBootstrapShardEnvelope struct {
	_               struct{} `cbor:",toarray"`
	Body, Signature []byte
}
type CandidateBootstrapShardFixtureForTest struct {
	Directory                 CandidateOCIRootBinding
	DirectoryObject           nextwire.ObjectID
	Roots                     []*CandidateOCIFixtureEncodedRoot
	MaxObjects, ManifestBytes int
}

func candidateBootstrapOrdinal(id nextwire.ObjectID, groups uint8) uint8 { return id[0] % groups }
func candidateBootstrapShardRoot(owner nextwire.RecordRef, groups, ordinal uint8) CandidateFixtureRootID {
	h := sha512.New384()
	_, _ = h.Write([]byte(bootstrapShardDomain))
	_, _ = h.Write(owner.Statement[:])
	_, _ = h.Write(owner.Object[:])
	_, _ = h.Write([]byte{groups, ordinal})
	var id CandidateFixtureRootID
	copy(id[:], h.Sum(nil))
	return id
}
func candidateBootstrapDescriptors(objects [][]byte) ([]candidateFixtureDescriptor, error) {
	items := make([]candidateFixtureDescriptor, 0, len(objects))
	for _, raw := range objects {
		if len(raw) == 0 {
			return nil, artifact.ErrInvalid
		}
		items = append(items, candidateFixtureDescriptor{Object: sha512.Sum384(raw), Descriptor: sha256.Sum256(raw), Bytes: uint64(len(raw))})
	}
	slices.SortFunc(items, func(a, b candidateFixtureDescriptor) int { return bytes.Compare(a.Object[:], b.Object[:]) })
	for i := 1; i < len(items); i++ {
		if items[i-1].Object == items[i].Object {
			return nil, artifact.ErrInvalid
		}
	}
	return items, nil
}
func candidateBootstrapIndexDigest(objects [][]byte, limit int) (CandidateFixtureManifestID, error) {
	items, err := candidateBootstrapDescriptors(objects)
	if err != nil {
		return CandidateFixtureManifestID{}, err
	}
	raw, err := artifact.EncodeBounded(items, limit)
	if err != nil {
		return CandidateFixtureManifestID{}, err
	}
	return sha256.Sum256(raw), nil
}

// This isolated fixture uses the real existing OCI descriptor model but
// a *different* root-address domain. It never changes regular root
// constructor/manifest budgets or any normative record.
func candidateEncodeBootstrapShard(logical CandidateFixtureLocator, groups, ordinal uint8, objects [][]byte, b CandidateOCIBudget) (*CandidateOCIFixtureEncodedRoot, error) {
	if len(objects) == 0 || len(objects) > b.MaxObjectsPerRoot {
		return nil, nextwire.ErrPayloadBudget
	}
	loc := logical
	loc.Root = candidateBootstrapShardRoot(logical.Owner, groups, ordinal)
	var err error
	loc.Manifest, err = candidateBootstrapIndexDigest(objects, b.MaxManifestBytes)
	if err != nil {
		return nil, err
	}
	config := ocispec.Descriptor{MediaType: ocispec.MediaTypeEmptyJSON, Digest: digest.FromBytes([]byte("{}")), Size: 2}
	m := ocispec.Manifest{SchemaVersion: 2, MediaType: ocispec.MediaTypeImageManifest, Config: config, Annotations: candidateFixtureOCIAnnotations(&loc)}
	blobs := make([]CandidateOCIFixtureBlob, 0, len(objects))
	for _, raw := range objects {
		id := sha512.Sum384(raw)
		d := ocispec.Descriptor{MediaType: candidateObjectMedia, Digest: digest.FromBytes(raw), Size: int64(len(raw)), Annotations: map[string]string{candidateObjectAnnotation: hex.EncodeToString(id[:])}}
		m.Layers = append(m.Layers, d)
		blobs = append(blobs, CandidateOCIFixtureBlob{Descriptor: d, Bytes: raw})
	}
	wire, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	if len(wire) > b.MaxManifestBytes {
		return nil, nextwire.ErrPayloadBudget
	}
	if _, err = candidateDecodeOCIManifest(wire, &loc, b); err != nil {
		return nil, err
	}
	return &CandidateOCIFixtureEncodedRoot{Binding: CandidateOCIRootBinding{Locator: loc, Manifest: sha256.Sum256(wire)}, Manifest: ocispec.Descriptor{MediaType: m.MediaType, Digest: digest.FromBytes(wire), Size: int64(len(wire))}, ManifestBytes: wire, Blobs: blobs}, nil
}
func BuildCandidateBootstrapShardsForTest(bundle *CandidateFixtureBundle, logical CandidateFixtureLocator, groups uint8, signer signing.Signer, b CandidateOCIBudget) (*CandidateBootstrapShardFixtureForTest, error) {
	if bundle == nil || signer == nil || logical.Role != CandidateFixtureAnchorControl || bundle.Owner != logical.Owner || bundle.Role != logical.Role || groups < 2 || groups > 16 || int(groups)+1 > b.MaxRoots {
		return nil, artifact.ErrInvalid
	}
	index, err := candidateBootstrapIndexDigest(bundle.Objects, b.MaxManifestBytes)
	if err != nil || index != logical.Manifest {
		return nil, ErrReference
	}
	parts := make([][][]byte, groups)
	for _, raw := range bundle.Objects {
		i := candidateBootstrapOrdinal(sha512.Sum384(raw), groups)
		parts[i] = append(parts[i], raw)
	}
	dir := candidateBootstrapShardDirectory{Logical: logical, Groups: groups, Refs: make([]candidateBootstrapShardRef, groups)}
	out := &CandidateBootstrapShardFixtureForTest{}
	for i, objects := range parts {
		root, err := candidateEncodeBootstrapShard(logical, groups, uint8(i), objects, b)
		if err != nil {
			return nil, err
		}
		dir.Refs[i] = candidateBootstrapShardRef{Ordinal: uint8(i), Binding: root.Binding, Count: uint64(len(objects))}
		out.Roots = append(out.Roots, root)
		out.MaxObjects = max(out.MaxObjects, len(objects))
		out.ManifestBytes += len(root.ManifestBytes)
	}
	body, err := artifact.EncodeBounded(&dir, b.MaxManifestBytes)
	if err != nil {
		return nil, err
	}
	sig, err := signer.Sign(bootstrapShardDomain, body)
	if err != nil {
		return nil, err
	}
	wire, err := artifact.EncodeBounded(&candidateBootstrapShardEnvelope{Body: body, Signature: sig}, b.MaxManifestBytes)
	if err != nil {
		return nil, err
	}
	root, err := candidateEncodeBootstrapShard(logical, groups, bootstrapShardDirectoryOrdinal, [][]byte{wire}, b)
	if err != nil {
		return nil, err
	}
	out.Roots = append(out.Roots, root)
	out.Directory, out.DirectoryObject = root.Binding, sha512.Sum384(wire)
	out.ManifestBytes += len(root.ManifestBytes)
	return out, nil
}

type candidateBootstrapShardSession struct {
	base      *CandidateFixtureOCIReader
	ordinary  candidateObjectReader
	directory candidateBootstrapShardDirectory
	manifests map[CandidateFixtureLocator]map[nextwire.ObjectID]ocispec.Descriptor
}

func (s *candidateBootstrapShardSession) get(ctx context.Context, ref CandidateOCIRootBinding, id nextwire.ObjectID, maxBytes int) ([]byte, error) {
	loc := ref.Locator
	desc, ok := s.manifests[loc]
	if !ok {
		var err error
		desc, err = candidateFetchOCIManifest(ctx, s.base.transport, &loc, ref.Manifest, s.base.budget)
		if err != nil {
			return nil, err
		}
		s.manifests[loc] = desc
	}
	d, ok := desc[id]
	if !ok {
		return nil, ErrFixtureObjectMissing
	}
	if d.Size <= 0 || d.Size > int64(maxBytes) {
		return nil, nextwire.ErrPayloadBudget
	}
	readDesc := d
	readDesc.Annotations = nil
	raw, err := s.base.transport.ReadBlob(ctx, loc.Placement, &readDesc, maxBytes)
	if err != nil {
		return nil, err
	}
	if err = candidateCheckDescriptor(raw, &d, maxBytes); err != nil {
		return nil, err
	}
	if nextwire.ObjectID(sha512.Sum384(raw)) != id {
		return nil, ErrReference
	}
	return raw, nil
}
func (s *candidateBootstrapShardSession) Get(ctx context.Context, loc *CandidateFixtureLocator, id nextwire.ObjectID, maxBytes int) ([]byte, error) {
	if loc == nil {
		return nil, artifact.ErrInvalid
	}
	if *loc != s.directory.Logical {
		return s.ordinary.Get(ctx, loc, id, maxBytes)
	}
	slot := candidateBootstrapOrdinal(id, s.directory.Groups)
	ref := s.directory.Refs[slot]
	raw, err := s.get(ctx, ref.Binding, id, maxBytes)
	if err != nil {
		return nil, err
	}
	desc := s.manifests[ref.Binding.Locator]
	if uint64(len(desc)) != ref.Count {
		return nil, ErrReference
	}
	for k := range desc {
		if candidateBootstrapOrdinal(k, s.directory.Groups) != slot {
			return nil, ErrReference
		}
	}
	return raw, nil
}
func (s *candidateBootstrapShardSession) verifyInventory(ctx context.Context) error {
	var all []candidateFixtureDescriptor
	for _, r := range s.directory.Refs {
		loc := r.Binding.Locator
		desc, ok := s.manifests[loc]
		if !ok {
			var err error
			desc, err = candidateFetchOCIManifest(ctx, s.base.transport, &loc, r.Binding.Manifest, s.base.budget)
			if err != nil {
				return err
			}
			s.manifests[loc] = desc
		}
		if uint64(len(desc)) != r.Count {
			return ErrReference
		}
		for id, d := range desc {
			if candidateBootstrapOrdinal(id, s.directory.Groups) != r.Ordinal {
				return ErrReference
			}
			v, err := candidateLayer(&d)
			if err != nil || v.Object != id {
				return ErrReference
			}
			all = append(all, v)
		}
	}
	slices.SortFunc(all, func(a, b candidateFixtureDescriptor) int { return bytes.Compare(a.Object[:], b.Object[:]) })
	for i := 1; i < len(all); i++ {
		if all[i-1].Object == all[i].Object {
			return ErrReference
		}
	}
	wire, err := artifact.EncodeBounded(all, s.base.budget.MaxManifestBytes)
	if err != nil || CandidateFixtureManifestID(sha256.Sum256(wire)) != s.directory.Logical.Manifest {
		return ErrReference
	}
	return nil
}
func (s *candidateBootstrapShardSession) candidateOperation() (candidateObjectReader, error) {
	return s, nil
}
func candidateCheckBootstrapDirectory(d *candidateBootstrapShardDirectory, in *CandidateFixtureInput, b CandidateOCIBudget) error {
	if d.Logical != in.Anchor || d.Groups < 2 || d.Groups > 16 || len(d.Refs) != int(d.Groups) || len(d.Refs)+1 > b.MaxRoots {
		return ErrReference
	}
	for i, r := range d.Refs {
		loc := r.Binding.Locator
		if int(r.Ordinal) != i || loc.Owner != d.Logical.Owner || loc.Placement != d.Logical.Placement || loc.Role != d.Logical.Role || loc.Root != candidateBootstrapShardRoot(loc.Owner, d.Groups, r.Ordinal) || r.Count == 0 || r.Count > uint64(b.MaxObjectsPerRoot) {
			return ErrReference
		}
	}
	return nil
}
func candidateOpenBootstrapDirectory(ctx context.Context, base *CandidateFixtureOCIReader, dir CandidateOCIRootBinding, id nextwire.ObjectID, in *CandidateFixtureInput, b CandidateFixtureBudget) (*candidateBootstrapShardSession, *candidateInitialTrust, error) {
	ordinary, err := base.candidateOperation()
	if err != nil {
		return nil, nil, err
	}
	s := &candidateBootstrapShardSession{base: base, ordinary: ordinary, manifests: make(map[CandidateFixtureLocator]map[nextwire.ObjectID]ocispec.Descriptor)}
	raw, err := s.get(ctx, dir, id, b.MaxRecordBytes)
	if err != nil {
		return nil, nil, err
	}
	var env candidateBootstrapShardEnvelope
	if err = artifact.DecodeBounded(raw, &env, b.MaxRecordBytes); err != nil {
		return nil, nil, err
	}
	if err = artifact.DecodeBounded(env.Body, &s.directory, b.MaxRecordBytes); err != nil {
		return nil, nil, err
	}
	if err = candidateCheckBootstrapDirectory(&s.directory, in, base.budget); err != nil {
		return nil, nil, err
	}
	loc := dir.Locator
	if loc.Root != candidateBootstrapShardRoot(in.Anchor.Owner, s.directory.Groups, bootstrapShardDirectoryOrdinal) || loc.Owner != in.Anchor.Owner || loc.Role != in.Anchor.Role || loc.Placement != in.Anchor.Placement || len(s.manifests[loc]) != 1 {
		return nil, nil, ErrReference
	}
	// Only initial public proof reads before verifying the directory
	// signature: exact Root/Grant/authority card and signed Anchor.
	trust, err := checkCandidatePublicInitialTrust(ctx, s, in, b)
	if err != nil {
		return nil, nil, err
	}
	if err = signing.Verify(trust.card.Key, bootstrapShardDomain, env.Body, env.Signature); err != nil {
		return nil, nil, err
	}
	if err = s.verifyInventory(ctx); err != nil {
		return nil, nil, err
	}
	return s, trust, nil
}

type CandidateBootstrapShardReadbackForTest struct {
	View                                  nextwire.SnapshotDigest
	Live                                  int
	HPKE, RosterBootstrapPages, RolePages int
}

func RunCandidateBootstrapShardedReplayForTest(ctx context.Context, base *CandidateFixtureOCIReader, dir CandidateOCIRootBinding, id nextwire.ObjectID, in *CandidateFixtureInput, b CandidateFixtureBudget) (*CandidateFixtureReplayResult, error) {
	return secretmem.Run(func() (*CandidateFixtureReplayResult, error) {
		s, _, err := candidateOpenBootstrapDirectory(ctx, base, dir, id, in, b)
		if err != nil {
			return nil, err
		}
		return runCandidateFixtureReplay(ctx, s, in, b)
	})
}

// This separate fresh selected reopen works only after verifying all
// emergency membership pages in the same test operation first. No
// durable pin/newest-head claim. Fresh session has no manifest cache.
func CheckCandidateBootstrapShardedFreshForTest(ctx context.Context, base *CandidateFixtureOCIReader, dir CandidateOCIRootBinding, id nextwire.ObjectID, in *CandidateFixtureInput, b CandidateFixtureBudget, afterBootstrap func()) (*CandidateBootstrapShardReadbackForTest, error) {
	return secretmem.Run(func() (*CandidateBootstrapShardReadbackForTest, error) {
		s, t, err := candidateOpenBootstrapDirectory(ctx, base, dir, id, in, b)
		if err != nil {
			return nil, err
		}
		complete, err := candidateOpenScope(ctx, s, t, in.Identity, b)
		if err != nil {
			return nil, err
		}
		complete.close()
		if afterBootstrap != nil {
			afterBootstrap()
		}
		fresh, err := base.candidateOperation()
		if err != nil {
			return nil, err
		}
		s.ordinary = fresh
		clear(s.manifests)
		t.pathIndex = nil
		t.verifiedCards = make(map[nextwire.DeviceID]*nextwire.DeviceCard)
		return candidateBootstrapFreshSelected(ctx, s, t, in, b)

	})
}

func candidateBootstrapFreshSelected(ctx context.Context, reader candidateObjectReader, t *candidateInitialTrust, in *CandidateFixtureInput, b CandidateFixtureBudget) (*CandidateBootstrapShardReadbackForTest, error) {
	scope, err := candidateOpenTransitionScope(ctx, reader, t, in.Identity, b)
	if err != nil {
		return nil, err
	}
	defer scope.close()
	snap, err := candidateSnapshot(ctx, reader, scope, t.anchor, &in.Snapshot, b)
	if err != nil {
		return nil, err
	}
	records, err := candidateCommitRecords(ctx, reader, scope, in.Commits, b)
	if err != nil {
		return nil, err
	}
	core, err := replayEpochCore(t.anchor, snap.candidates, records, b.Replay)
	if err != nil {
		return nil, err
	}
	view, err := nextwire.SuppliedSnapshotDigest(core.live, t.anchor.body.Scope, scope.key, b.Payload)
	if err != nil {
		return nil, err
	}
	return &CandidateBootstrapShardReadbackForTest{View: view, Live: len(core.live), HPKE: scope.readerHPKEOpens, RosterBootstrapPages: scope.bootstrapPages, RolePages: scope.rolePages}, nil
}
func CheckCandidateBootstrapFlatFreshForTest(ctx context.Context, base *CandidateFixtureOCIReader, in *CandidateFixtureInput, b CandidateFixtureBudget, afterBootstrap func()) (*CandidateBootstrapShardReadbackForTest, error) {
	return secretmem.Run(func() (*CandidateBootstrapShardReadbackForTest, error) {
		r, err := base.candidateOperation()
		if err != nil {
			return nil, err
		}
		trust, err := checkCandidateInitialTrust(ctx, r, in, b)
		if err != nil {
			return nil, err
		}
		complete, err := candidateOpenScope(ctx, r, trust, in.Identity, b)
		if err != nil {
			return nil, err
		}
		complete.close()
		if afterBootstrap != nil {
			afterBootstrap()
		}
		fresh, err := base.candidateOperation()
		if err != nil {
			return nil, err
		}
		trust.pathIndex = nil
		trust.verifiedCards = make(map[nextwire.DeviceID]*nextwire.DeviceCard)
		return candidateBootstrapFreshSelected(ctx, fresh, trust, in, b)
	})
}
