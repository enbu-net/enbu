package nexttrust

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"errors"
	"sort"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// CandidateFixture placement and root-role types are local test-harness
// locators, NOT #932's undecided normative OCI/S3 addressing or a GHCR
// package-version ID. A root and a manifest are distinct addresses, and
// neither substitutes for a protocol object SHA-384.
type CandidateFixturePlacement uint8

const (
	CandidateFixtureControl CandidateFixturePlacement = iota + 1
	CandidateFixtureData
)

type CandidateFixtureRole uint8

const (
	CandidateFixtureRootRecord CandidateFixtureRole = iota + 1
	CandidateFixtureGrantRecord
	CandidateFixtureAnchorControl
	CandidateFixtureSnapshotRoot
	CandidateFixtureCommitRoot
	CandidateFixtureCoverageRoot
	CandidateFixtureCoverageCarry
	CandidateFixtureJoinRequest
)

func (r CandidateFixtureRole) placement() (CandidateFixturePlacement, bool) {
	switch r {
	case CandidateFixtureRootRecord, CandidateFixtureGrantRecord, CandidateFixtureAnchorControl, CandidateFixtureCoverageRoot, CandidateFixtureCoverageCarry:
		return CandidateFixtureControl, true
	case CandidateFixtureSnapshotRoot, CandidateFixtureCommitRoot, CandidateFixtureJoinRequest:
		return CandidateFixtureData, true
	default:
		return 0, false
	}
}

type CandidateFixtureRootID [48]byte
type CandidateFixtureManifestID [32]byte
type CandidateFixtureDescriptorID [32]byte

type CandidateFixtureLocator struct {
	Placement CandidateFixturePlacement
	Role      CandidateFixtureRole
	Owner     nextwire.RecordRef
	Root      CandidateFixtureRootID
	Manifest  CandidateFixtureManifestID
}

type CandidateFixtureBundle struct {
	Role    CandidateFixtureRole
	Owner   nextwire.RecordRef
	Objects [][]byte
}
type CandidateFixtureReaderBudget struct{ MaxRoots, MaxObjects, MaxBytes int }

// candidateFixtureManifest is a deliberately fixture-only canonical
// descriptor index. SHA-256 models backend descriptor addressing; the
// SHA-384 names are separately verified on every read. No normative root
// manifest format, tag aliasing or package deletion is implied.
type candidateFixtureDescriptor struct {
	_          struct{} `cbor:",toarray"`
	Object     nextwire.ObjectID
	Descriptor CandidateFixtureDescriptorID
	Bytes      uint64
}
type candidateFixtureObject struct {
	descriptor candidateFixtureDescriptor
	wire       []byte
}
type candidateFixtureRoot struct {
	manifest []byte
	objects  map[nextwire.ObjectID]candidateFixtureObject
}

type CandidateFixtureReader struct {
	roots map[CandidateFixtureLocator]candidateFixtureRoot
}

var ErrFixtureObjectMissing = errors.New("candidate fixture exact root/object locator not found")

func fixtureRootAddress(role CandidateFixtureRole, owner nextwire.RecordRef) CandidateFixtureRootID {
	h := sha512.New384()
	_, _ = h.Write([]byte("enbu.fixture.root.v1"))
	_, _ = h.Write([]byte{byte(role)})
	_, _ = h.Write(owner.Statement[:])
	_, _ = h.Write(owner.Object[:])
	var id CandidateFixtureRootID
	copy(id[:], h.Sum(nil))
	return id
}

// BuildCandidateFixtureReader creates a bounded immutable in-memory
// fixture with exact root-local descriptor indexes. Clones object bytes
// once so later changes to caller input cannot alter a retained root.
// There is no network, publication/removal, global object search or
// GHCR access. Multiple roots can independently own the same object.
func BuildCandidateFixtureReader(bundles []CandidateFixtureBundle, budget CandidateFixtureReaderBudget) (*CandidateFixtureReader, []CandidateFixtureLocator, error) {
	if len(bundles) > budget.MaxRoots || budget.MaxObjects < 0 || budget.MaxBytes < 0 {
		return nil, nil, nextwire.ErrPayloadBudget
	}
	r := &CandidateFixtureReader{roots: make(map[CandidateFixtureLocator]candidateFixtureRoot, len(bundles))}
	locators := make([]CandidateFixtureLocator, 0, len(bundles))
	seen := make(map[CandidateFixtureRootID]bool, len(bundles))
	remainingObjects, remainingBytes := budget.MaxObjects, budget.MaxBytes
	for i := range bundles {
		b := &bundles[i]
		if len(b.Objects) > remainingObjects {
			return nil, nil, nextwire.ErrPayloadBudget
		}
		remainingObjects -= len(b.Objects)
		loc, root, used, err := buildFixtureRoot(b, remainingBytes)
		if err != nil {
			return nil, nil, err
		}
		remainingBytes -= used
		if seen[loc.Root] {
			return nil, nil, artifact.ErrInvalid
		}
		seen[loc.Root] = true
		r.roots[loc] = root
		locators = append(locators, loc)
	}
	return r, locators, nil
}
func buildFixtureRoot(b *CandidateFixtureBundle, remaining int) (CandidateFixtureLocator, candidateFixtureRoot, int, error) {
	placement, ok := b.Role.placement()
	if !ok || len(b.Objects) == 0 {
		return CandidateFixtureLocator{}, candidateFixtureRoot{}, 0, artifact.ErrInvalid
	}
	root := candidateFixtureRoot{objects: make(map[nextwire.ObjectID]candidateFixtureObject, len(b.Objects))}
	descs := make([]candidateFixtureDescriptor, 0, len(b.Objects))
	used := 0
	for _, raw := range b.Objects {
		if len(raw) == 0 {
			return CandidateFixtureLocator{}, candidateFixtureRoot{}, 0, artifact.ErrInvalid
		}
		if len(raw) > remaining-used {
			return CandidateFixtureLocator{}, candidateFixtureRoot{}, 0, nextwire.ErrPayloadBudget
		}
		used += len(raw)
		desc := candidateFixtureDescriptor{Object: nextwire.ObjectID(sha512.Sum384(raw)), Descriptor: CandidateFixtureDescriptorID(sha256.Sum256(raw)), Bytes: uint64(len(raw))}
		if _, exists := root.objects[desc.Object]; exists {
			return CandidateFixtureLocator{}, candidateFixtureRoot{}, 0, artifact.ErrInvalid
		}
		root.objects[desc.Object] = candidateFixtureObject{descriptor: desc, wire: bytes.Clone(raw)}
		descs = append(descs, desc)
	}
	sort.Slice(descs, func(i, j int) bool { return bytes.Compare(descs[i].Object[:], descs[j].Object[:]) < 0 })
	manifest, err := artifact.EncodeBounded(descs, remaining-used)
	if err != nil {
		return CandidateFixtureLocator{}, candidateFixtureRoot{}, 0, nextwire.ErrPayloadBudget
	}
	root.manifest = manifest
	used += len(manifest)
	return CandidateFixtureLocator{Placement: placement, Role: b.Role, Owner: b.Owner, Root: fixtureRootAddress(b.Role, b.Owner), Manifest: CandidateFixtureManifestID(sha256.Sum256(manifest))}, root, used, nil
}

// Get validates the exact locator's manifest digest and referenced object
// SHA-384, independent SHA-256 descriptor and size. No other root can be
// consulted if the requested one does not own this object.
func (r *CandidateFixtureReader) Get(ctx context.Context, loc *CandidateFixtureLocator, id nextwire.ObjectID, maxBytes int) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if r == nil || r.roots == nil || loc == nil {
		return nil, artifact.ErrInvalid
	}
	root, ok := r.roots[*loc]
	if !ok {
		return nil, ErrFixtureObjectMissing
	}
	if CandidateFixtureManifestID(sha256.Sum256(root.manifest)) != loc.Manifest {
		return nil, ErrReference
	}
	o, ok := root.objects[id]
	if !ok {
		return nil, ErrFixtureObjectMissing
	}
	if len(o.wire) > maxBytes {
		return nil, nextwire.ErrPayloadBudget
	}
	if o.descriptor.Object != id || o.descriptor.Bytes != uint64(len(o.wire)) || nextwire.ObjectID(sha512.Sum384(o.wire)) != id || CandidateFixtureDescriptorID(sha256.Sum256(o.wire)) != o.descriptor.Descriptor {
		return nil, ErrReference
	}
	return bytes.Clone(o.wire), nil
}

// Only the isolated fixture sources in this package can start an
// operation. The caller cannot substitute a raw plaintext/key callback.
type candidateFixtureSource interface {
	candidateOperation() (candidateObjectReader, error)
}
type candidateObjectReader interface {
	Get(ctx context.Context, loc *CandidateFixtureLocator, id nextwire.ObjectID, maxBytes int) ([]byte, error)
}

func (r *CandidateFixtureReader) candidateOperation() (candidateObjectReader, error) {
	if r == nil || r.roots == nil {
		return nil, artifact.ErrInvalid
	}
	return r, nil
}
