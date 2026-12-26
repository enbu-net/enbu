package nexttrust

import (
	"bytes"
	"context"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
)

// This is a bounded local witness, not a remote locator-directory
// protocol. The fixed order avoids a map encoding or ambient routes:
// Root, Grant, each permanent Anchor owner, current Snapshot, Coverage.
// Only the current Anchor retained hints are stored. Each refers
// directly to an earlier verified owner root, never a former hint map.
type candidateLocalAuthorityRouteRoot struct {
	_        struct{} `cbor:",toarray"`
	Locator  candidateLocalCheckpointLocator
	Manifest CandidateOCIManifestID
}
type candidateLocalAuthorityRouteEntry struct {
	_      struct{} `cbor:",toarray"`
	Object nextwire.ObjectID
	Owner  uint64
}
type candidateLocalAuthorityRoutes struct {
	_        struct{} `cbor:",toarray"`
	Roots    []candidateLocalAuthorityRouteRoot
	Retained []candidateLocalAuthorityRouteEntry
}

const candidateLocalAuthorityRouteLimit = 8192

func candidateAuthorityRouteLocators(access *CandidatePinnedCheckpointAccess, body *candidateLocalAuthorityPublic) ([]CandidateFixtureLocator, error) {
	if access == nil || access.Genesis != body.Pin.Value.Root || access.Device != body.Pin.Value.Device ||
		!candidateScaleReceiptLocator(&access.Root, body.Pin.Value.Root, CandidateFixtureRootRecord) ||
		!candidateScaleReceiptLocator(&access.Grant, body.Pin.Value.Grant, CandidateFixtureGrantRecord) {
		return nil, ErrCandidatePinIdentity
	}
	out := make([]CandidateFixtureLocator, 0, len(body.Owners)+4)
	out = append(out, access.Root, access.Grant)
	for i := range body.Owners {
		out = append(out, body.Owners[i].Location.locator())
	}
	out = append(out, body.Snapshot.locator(), body.Coverage.locator())
	return out, nil
}

func buildCandidateLocalAuthorityRoutes(ctx context.Context, source *CandidateDeltaFixtureReader, access *CandidatePinnedCheckpointAccess, body *candidateLocalAuthorityPublic, proof *candidateScaleAuthorityReceipt, session *candidateOCIReadSession) (*candidateLocalAuthorityRoutes, error) {
	if session != nil && session.source != source.source {
		return nil, ErrReference
	}
	current := source.byFull[proof.cut.Anchor]
	if len(current.Retained) > candidateLocalAuthorityRouteLimit {
		return nil, nextwire.ErrPayloadBudget
	}
	if err := candidateValidateScaleRoutes(source, proof, nil); err != nil {
		return nil, err
	}
	locs, err := candidateAuthorityRouteLocators(access, body)
	if err != nil {
		return nil, err
	}
	observed := make(map[CandidateFixtureLocator]map[nextwire.ObjectID]ocispec.Descriptor, len(locs))
	out := &candidateLocalAuthorityRoutes{Roots: make([]candidateLocalAuthorityRouteRoot, len(locs)), Retained: make([]candidateLocalAuthorityRouteEntry, 0, len(current.Retained))}
	for i := range locs {
		loc := &locs[i]
		manifest, ok := source.source.bindings[*loc]
		if !ok {
			return nil, ErrReference
		}
		// Check actual descriptor/root context at capture, not merely
		// that an untrusted caller provided a manifest digest.
		descriptors, err := candidateCaptureRoutedManifest(ctx, source.source, loc, manifest, session)
		if err != nil {
			return nil, err
		}

		observed[*loc] = descriptors
		out.Roots[i] = candidateLocalAuthorityRouteRoot{Locator: candidateLocalLocator(loc), Manifest: manifest}
	}
	if err = checkCandidateRoutedBindingDescriptors(&current.Owned, current.Retained, observed); err != nil {
		return nil, err
	}
	ids := make([]nextwire.ObjectID, 0, len(current.Retained))
	for id := range current.Retained {
		ids = append(ids, id)
	}
	sortAuthorityIDs(ids)
	for _, id := range ids {
		owner := current.Retained[id]
		anchored := proof.verified[owner.Owner]
		if !anchored.valid() || anchored.body.Seq >= proof.value.Sequence || proof.owners[anchored.body.Seq] != owner {
			return nil, ErrReference
		}
		out.Retained = append(out.Retained, candidateLocalAuthorityRouteEntry{Object: id, Owner: anchored.body.Seq})
	}
	return out, nil
}

func openCandidateLocalAuthorityRoutes(transport CandidateOCITransport, access *CandidatePinnedCheckpointAccess, body *candidateLocalAuthorityPublic, w *candidateLocalAuthorityRoutes, b CandidateOCIBudget) (*CandidateDeltaFixtureReader, error) {
	if transport == nil || w == nil || w.Retained == nil || len(w.Retained) > candidateLocalAuthorityRouteLimit {
		return nil, artifact.ErrInvalid
	}
	locs, err := candidateAuthorityRouteLocators(access, body)
	if err != nil {
		return nil, err
	}
	if len(w.Roots) != len(locs) || len(locs) > b.MaxRoots {
		return nil, ErrReference
	}
	roots := make([]CandidateOCIRootBinding, len(locs))
	for i := range locs {
		if w.Roots[i].Locator.locator() != locs[i] || w.Roots[i].Manifest == (CandidateOCIManifestID{}) {
			return nil, ErrReference
		}
		roots[i] = CandidateOCIRootBinding{Locator: locs[i], Manifest: w.Roots[i].Manifest}
	}
	source, err := NewCandidateFixtureOCIReader(transport, roots, b)
	if err != nil {
		return nil, err
	}
	bindings := make([]CandidateDeltaControlBinding, len(body.Owners))
	for i := range bindings {
		loc := locs[i+2]
		bindings[i] = CandidateDeltaControlBinding{Full: loc, Owned: loc}
	}
	current := &bindings[len(bindings)-1]
	current.Retained = make(map[nextwire.ObjectID]CandidateFixtureLocator, len(w.Retained))
	for i, e := range w.Retained {
		if e.Object == (nextwire.ObjectID{}) || e.Owner >= body.Pin.Value.Sequence || e.Object == current.Full.Owner.Object || i > 0 && bytes.Compare(w.Retained[i-1].Object[:], e.Object[:]) >= 0 {
			return nil, ErrReference
		}
		current.Retained[e.Object] = locs[e.Owner+2]
	}
	return NewCandidateDeltaFixtureReader(source, bindings, candidateLocalAuthorityRouteLimit)
}

// Every retained hint must exist in its declared actual immutable
// owner's descriptor index, and must not also shadow an introduced
// descriptor. This checks unused hints too without fetching their blobs.
func checkCandidateRoutedOwnerDescriptors(source *CandidateDeltaFixtureReader, observed map[CandidateFixtureLocator]map[nextwire.ObjectID]ocispec.Descriptor) error {
	for loc := range source.byFull {
		if err := checkCandidateRoutedBindingDescriptors(&loc, source.byFull[loc].Retained, observed); err != nil {
			return err
		}
	}
	return nil
}
func checkCandidateRoutedBindingDescriptors(loc *CandidateFixtureLocator, retained map[nextwire.ObjectID]CandidateFixtureLocator, observed map[CandidateFixtureLocator]map[nextwire.ObjectID]ocispec.Descriptor) error {
	current, ok := observed[*loc]
	if !ok {
		return ErrReference
	}
	for id := range retained {
		owner := retained[id]
		if _, duplicate := current[id]; duplicate {
			return ErrReference
		}
		if _, exists := observed[owner][id]; !exists {
			return ErrReference
		}
	}
	return nil
}

// Only the private session created by this exact actual readback can
// supply cached descriptors. The caller prechecks its exact source.
// No externally supplied or previous-operation cache enters this path.
func candidateCaptureRoutedManifest(ctx context.Context, source *CandidateFixtureOCIReader, loc *CandidateFixtureLocator, manifest CandidateOCIManifestID, session *candidateOCIReadSession) (map[nextwire.ObjectID]ocispec.Descriptor, error) {
	if source == nil || loc == nil {
		return nil, artifact.ErrInvalid
	}
	expected, ok := source.bindings[*loc]
	if !ok || expected != manifest || manifest == (CandidateOCIManifestID{}) {
		return nil, ErrReference
	}
	if session != nil {
		if session.source != source {
			return nil, ErrReference
		}
		if descriptors := session.manifests[*loc]; descriptors != nil {
			return descriptors, nil
		}
	}
	return candidateFetchOCIManifest(ctx, source.transport, loc, manifest, source.budget)
}
