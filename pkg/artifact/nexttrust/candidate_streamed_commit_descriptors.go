package nexttrust

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"math"
	"slices"
	"sort"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
)

// Separate structural descriptor result. It cannot be passed as the
// existing full byte-bundle publisher input. This is an observation
// after checked ciphertext readback, not later availability/authority.
type candidateStreamedCommitDescriptorRoot struct {
	locator   CandidateFixtureLocator
	inventory []candidateFixtureDescriptor // unique, first occurrence order
	layers    []ocispec.Descriptor
	encoding  *candidateFixtureOCIManifestEncoding
}

func (r *candidateStreamedCommitDescriptorRoot) matches(expected *CandidateOCIRootBinding, manifest *ocispec.Descriptor) error {
	if r == nil || r.encoding == nil || expected == nil || manifest == nil || r.encoding.binding != *expected || r.encoding.manifest.Digest != manifest.Digest || r.encoding.manifest.Size != manifest.Size || r.encoding.manifest.MediaType != manifest.MediaType {
		return ErrReference
	}
	return nil
}

// candidateDescribeObservedStreamedCommitRoot binds structurally
// canonical prefix bytes and a private same-scope material readback
// observation to the exact existing nonnormative fixture descriptor
// envelope. It checks Commit Ref/Changes ID and context, NOT author
// authorization or that encrypted Changes references this material
// (actual decrypted matching belongs to the future writer proof).
// No raw key, material digest or plaintext enters the OCI manifest.
func candidateDescribeObservedStreamedCommitRoot(owner nextwire.RecordRef, recordWire, changesWire []byte, observed *candidateStreamMaterialReadback, b CandidateCreationBudget, oci CandidateOCIBudget) (*candidateStreamedCommitDescriptorRoot, error) {
	if observed == nil {
		return nil, artifact.ErrInvalid
	}
	return candidateDescribeObservedStreamedCommitRoots(owner, recordWire, changesWire, []candidateStreamMaterialReadback{*observed}, b, oci)
}

// candidateDescribeObservedStreamedCommitRoots combines independently
// observed materials in signed edit order. No material/Changes author
// authorization follows from this structural descriptor result.
func candidateDescribeObservedStreamedCommitRoots(owner nextwire.RecordRef, recordWire, changesWire []byte, observed []candidateStreamMaterialReadback, b CandidateCreationBudget, oci CandidateOCIBudget) (*candidateStreamedCommitDescriptorRoot, error) {
	if len(observed) == 0 || len(observed) > b.Fixture.Material.MaxRequests || len(observed) > b.MaxChunks || owner.Statement == (nextwire.StatementID{}) || owner.Object == (nextwire.ObjectID{}) {
		return nil, artifact.ErrInvalid
	}
	first := &observed[0]
	if first.workspace == (nextwire.WorkspaceID{}) || first.scope == (nextwire.ScopeID{}) {
		return nil, artifact.ErrInvalid
	}
	prefix, e := candidateStreamedCommitPrefix(owner, recordWire, changesWire, first.workspace, first.scope, b)
	if e != nil {
		return nil, e
	}
	inventory, e := candidateStreamedUniqueInventory(prefix, observed, b)
	if e != nil {
		return nil, e
	}

	return candidateBuildStreamedRoot(owner, inventory, b, oci)
}

func candidateBuildStreamedRoot(owner nextwire.RecordRef, inventory []candidateFixtureDescriptor, b CandidateCreationBudget, oci CandidateOCIBudget) (*candidateStreamedCommitDescriptorRoot, error) {
	loc, e := candidateStreamedDescriptorLocator(owner, inventory, b.MaxPlanBytes, b.MaxChunks+2, oci)
	if e != nil {
		return nil, e
	}
	layers, e := candidateStreamedOCILayers(inventory)
	if e != nil {
		return nil, e
	}
	encoding, e := candidateEncodeFixtureOCIManifest(&loc, layers, oci)
	if e != nil {
		return nil, e
	}
	return &candidateStreamedCommitDescriptorRoot{locator: loc, inventory: inventory, layers: layers, encoding: encoding}, nil
}

func candidateStreamedCommitPrefix(owner nextwire.RecordRef, recordWire, changesWire []byte, workspace nextwire.WorkspaceID, scope nextwire.ScopeID, b CandidateCreationBudget) ([]candidateFixtureDescriptor, error) {
	if len(recordWire) == 0 || len(changesWire) == 0 || b.Fixture.MaxRecordBytes <= 0 || b.Fixture.MaxPackBytes <= 0 || len(recordWire) > b.Fixture.MaxRecordBytes || len(changesWire) > b.Fixture.MaxPackBytes {
		return nil, nextwire.ErrPayloadBudget
	}
	commit, e := nextwire.DecodeCommit(recordWire, b.Fixture.MaxRecordBytes)
	if e != nil {
		return nil, e
	}
	if commit.Ref != owner || commit.Commit.Workspace != workspace || commit.Commit.Scope != scope {
		return nil, ErrReference
	}
	changes, id, e := nextwire.DecodePack(changesWire, b.Fixture.MaxPackBytes)
	if e != nil {
		return nil, e
	}
	if id != commit.Commit.Changes || changes.Workspace != workspace || changes.Scope != scope || changes.Content != nextwire.Changes {
		return nil, ErrReference
	}
	if owner.Object == id {
		return nil, ErrReference
	}
	return []candidateFixtureDescriptor{{Object: owner.Object, Bytes: uint64(len(recordWire))}, {Object: id, Bytes: uint64(len(changesWire))}}, nil
}

type candidateStreamedDescriptorOccurrence struct {
	wireBytes  uint64
	plainBytes uint64
}

// Consume a complete material observation using subtraction before casting
// or addition. MaxFetchedBytes is the existing verifier plaintext budget;
// MaxPlanBytes additionally bounds cumulative fetched ciphertext
// occurrences (not merely unique physical root layers).
func candidateConsumeStreamObservation(remaining *CandidateCreationBudget, observed *candidateStreamMaterialReadback) error {
	if observed == nil || !observed.complete {
		return artifact.ErrInvalid
	}
	count, e := candidateStreamChunkCount(observed.size, *remaining)
	if e != nil {
		return e
	}
	if count <= 0 || len(observed.ordered) != count || observed.size > math.MaxInt {
		return artifact.ErrInvalid
	}
	for _, d := range observed.ordered {
		if d.Bytes == 0 || d.Bytes > math.MaxInt || remaining.MaxPlanBytes <= 0 || d.Bytes > uint64(remaining.MaxPlanBytes) {
			return nextwire.ErrPayloadBudget
		}
		remaining.MaxPlanBytes -= int(d.Bytes)
	}
	remaining.MaxMaterialBytes -= int(observed.size)
	remaining.MaxChunks -= count
	remaining.Fixture.Material.MaxRequests--
	remaining.Fixture.Material.MaxChunks -= uint64(count)
	remaining.Fixture.Material.MaxFetchedBytes -= observed.size
	return nil
}

// Fresh readback of every material, with operation-wide budgets consumed
// before fetching the next. Any failed later material yields no partial
// observation. No durable retention or authorization claim.
func candidateObserveStreamedMaterials(ctx context.Context, workspace nextwire.WorkspaceID, scope nextwire.ScopeID, spool candidateMaterialReadSpool, blobs []*nextwire.BlobMaterial, b CandidateCreationBudget) ([]candidateStreamMaterialReadback, error) {
	if len(blobs) == 0 || len(blobs) > b.Fixture.Material.MaxRequests || len(blobs) > b.MaxChunks || b.MaxChunks > 4096 {
		return nil, nextwire.ErrPayloadBudget
	}
	out := make([]candidateStreamMaterialReadback, 0, len(blobs))
	for _, blob := range blobs {
		observed, e := observeCandidateStreamMaterialDescriptors(ctx, workspace, scope, spool, blob, b)
		if e != nil {
			return nil, e
		}
		if e = candidateConsumeStreamObservation(&b, &observed); e != nil {
			return nil, e
		}
		out = append(out, observed)
	}
	return out, nil
}

func candidateStreamedUniqueInventory(prefix []candidateFixtureDescriptor, observed []candidateStreamMaterialReadback, b CandidateCreationBudget) ([]candidateFixtureDescriptor, error) {
	// Prefix is exactly Commit and Changes; material references can
	// repeat across positions/materials, but inventory layers are unique.
	if len(prefix) != 2 || prefix[0].Object == prefix[1].Object || b.MaxChunks < 0 || b.MaxChunks > 4096 {
		return nil, artifact.ErrInvalid
	}
	out := make([]candidateFixtureDescriptor, 0, 2+min(b.MaxChunks, 64))
	out = append(out, prefix...)
	seen := make(map[nextwire.ObjectID]candidateStreamedDescriptorOccurrence)
	remaining := b
	for i := range observed {
		o := &observed[i]
		if o.workspace != observed[0].workspace || o.scope != observed[0].scope {
			return nil, ErrReference
		}
		if e := candidateConsumeStreamObservation(&remaining, o); e != nil {
			return nil, e
		}
		var e error
		out, e = candidateAppendStreamedMaterialInventory(out, o, seen, b)
		if e != nil {
			return nil, e
		}
	}
	return out, nil
}

func candidateAppendStreamedMaterialInventory(out []candidateFixtureDescriptor, observed *candidateStreamMaterialReadback, seen map[nextwire.ObjectID]candidateStreamedDescriptorOccurrence, b CandidateCreationBudget) ([]candidateFixtureDescriptor, error) {
	left := observed.size
	for _, d := range observed.ordered {
		plain := min(left, nextwire.MaterialChunkBytes)
		packLimit := min(b.Fixture.MaxPackBytes, b.Fixture.Material.MaxPackBytes, int(plain)+512)
		if packLimit <= 0 {
			return nil, nextwire.ErrPayloadBudget
		}
		if plain == 0 || d.Object == (nextwire.ObjectID{}) || d.Object == out[0].Object || d.Object == out[1].Object || d.Bytes <= plain || d.Bytes > uint64(packLimit) {
			return nil, ErrReference
		}
		left -= plain
		occurrence := candidateStreamedDescriptorOccurrence{wireBytes: d.Bytes, plainBytes: plain}
		if prior, ok := seen[d.Object]; ok {
			if prior != occurrence {
				return nil, ErrReference
			}
			continue
		}
		seen[d.Object] = occurrence
		out = append(out, d)
	}
	if left != 0 {
		return nil, ErrReference
	}
	return out, nil
}

// Same sorted unique tuple index as buildFixtureRoot, checked budget
// includes physical object sizes and index bytes. OCI layers keep
// inventory order, not this sorted logical index order.
func candidateStreamedDescriptorLocator(owner nextwire.RecordRef, inventory []candidateFixtureDescriptor, maxBytes, maxObjects int, oci CandidateOCIBudget) (CandidateFixtureLocator, error) {
	if owner.Statement == (nextwire.StatementID{}) || owner.Object == (nextwire.ObjectID{}) || len(inventory) == 0 || len(inventory) > maxObjects || len(inventory) > oci.MaxObjectsPerRoot || oci.MaxManifestBytes <= 0 || oci.MaxManifestBytes > 64<<20 || maxBytes <= 0 {
		return CandidateFixtureLocator{}, artifact.ErrInvalid
	}
	remain := maxBytes
	ownerFound := false
	sorted := slices.Clone(inventory)
	sort.Slice(sorted, func(i, j int) bool { return bytes.Compare(sorted[i].Object[:], sorted[j].Object[:]) < 0 })
	for i, d := range sorted {
		if remain <= 0 || d.Object == (nextwire.ObjectID{}) || d.Bytes == 0 || d.Bytes > math.MaxInt || d.Bytes > uint64(remain) {
			return CandidateFixtureLocator{}, nextwire.ErrPayloadBudget
		}
		if i > 0 && sorted[i-1].Object == d.Object {
			return CandidateFixtureLocator{}, artifact.ErrInvalid
		}
		if d.Object == owner.Object {
			ownerFound = true
		}
		remain -= int(d.Bytes)
	}
	if !ownerFound {
		return CandidateFixtureLocator{}, ErrReference
	}
	index, e := artifact.EncodeBounded(sorted, min(remain, oci.MaxManifestBytes))
	if e != nil {
		return CandidateFixtureLocator{}, nextwire.ErrPayloadBudget
	}
	return CandidateFixtureLocator{Placement: CandidateFixtureData, Role: CandidateFixtureCommitRoot, Owner: owner, Root: fixtureRootAddress(CandidateFixtureCommitRoot, owner), Manifest: CandidateFixtureManifestID(sha256.Sum256(index))}, nil
}
func candidateStreamedOCILayers(inventory []candidateFixtureDescriptor) ([]ocispec.Descriptor, error) {
	out := make([]ocispec.Descriptor, 0, len(inventory))
	for _, d := range inventory {
		if d.Object == (nextwire.ObjectID{}) || d.Bytes == 0 || d.Bytes > math.MaxInt64 {
			return nil, artifact.ErrInvalid
		}
		out = append(out, ocispec.Descriptor{MediaType: candidateObjectMedia, Digest: digest.NewDigestFromEncoded(digest.SHA256, hex.EncodeToString(d.Object[:])), Size: int64(d.Bytes)})
	}
	return out, nil
}
