package nexttrust

import (
	"maps"

	"github.com/enbu-net/enbu/pkg/artifact"
)

// CandidateRoutedServiceContext projects actual verified local resolver
// evidence only into the experimental service's internal typed inputs.
// It is not an RPC/UI DTO or normative remote owner directory.
type CandidateRoutedServiceContext struct {
	Initial    CandidateFixtureInput
	Prior      *CandidateScaleAuthorityReceipt
	Bindings   []CandidateOCIRootBinding
	Routes     []CandidateDeltaControlBinding
	KnownJoins []CandidateFixtureLocator
	MaxRoutes  int
}

func ProjectCandidateRoutedServiceContext(r *CandidateRoutedAuthorityReopen, access *CandidatePinnedCheckpointAccess, known []CandidateOCIRootBinding) (*CandidateRoutedServiceContext, error) {
	if r == nil || !r.Authority.valid() || r.proof != r.Authority.proof || r.source != r.Reader || r.Reader == nil || r.Reader.source == nil || access == nil {
		return nil, artifact.ErrInvalid
	}
	p := r.proof
	if p.pathMode != CandidateFixtureDirectPath {
		return nil, ErrHandoverUnsupported
	}
	if access.Genesis != p.value.Root || access.Device != p.value.Device || !candidateScaleReceiptLocator(&access.Root, p.value.Root, CandidateFixtureRootRecord) || !candidateScaleReceiptLocator(&access.Grant, p.value.Grant, CandidateFixtureGrantRecord) {
		return nil, ErrCandidatePinIdentity
	}
	if err := candidateValidateScaleRoutes(r.Reader, p, nil); err != nil {
		return nil, err
	}
	source := r.Reader.source
	if len(known) > source.budget.MaxRoots-len(source.bindings) {
		return nil, artifact.ErrInvalid
	}
	out := &CandidateRoutedServiceContext{Initial: CandidateFixtureInput{Genesis: access.Genesis, Root: access.Root, Grant: access.Grant, Anchor: p.owners[0], Device: access.Device, PathMode: CandidateFixtureDirectPath}, Prior: r.Authority, Bindings: make([]CandidateOCIRootBinding, 0, len(source.bindings)+len(known)), Routes: make([]CandidateDeltaControlBinding, 0, len(p.owners)), KnownJoins: make([]CandidateFixtureLocator, 0, len(known))}
	if p.value.Sequence == 0 {
		out.Initial.Snapshot = p.cut.Snapshot
	}
	locs := make([]CandidateFixtureLocator, 0, len(p.owners)+4)
	locs = append(locs, access.Root, access.Grant)
	locs = append(locs, p.owners...)
	locs = append(locs, p.cut.Snapshot, p.cut.Coverage)
	if len(locs) != len(source.bindings) {
		return nil, ErrReference
	}
	for i := range locs {
		loc := &locs[i]
		manifest, ok := source.bindings[*loc]
		if !ok {
			return nil, ErrReference
		}
		out.Bindings = append(out.Bindings, CandidateOCIRootBinding{Locator: *loc, Manifest: manifest})
	}
	for i := range p.owners {
		binding := r.Reader.byFull[p.owners[i]]
		binding.Retained = maps.Clone(binding.Retained)
		out.MaxRoutes += len(binding.Retained)
		out.Routes = append(out.Routes, binding)
	}
	// Known Join roots are only explicit bounded candidates. The service
	// independently reviews their actual signed content and pending
	// selection role before allowing an operation.
	seen := make(map[CandidateFixtureRootID]bool, len(known))
	for i := range known {
		join := &known[i]
		if !candidateScaleReceiptLocator(&join.Locator, join.Locator.Owner, CandidateFixtureJoinRequest) || join.Manifest == (CandidateOCIManifestID{}) || seen[join.Locator.Root] {
			return nil, ErrReference
		}
		seen[join.Locator.Root] = true
		out.Bindings = append(out.Bindings, *join)
		out.KnownJoins = append(out.KnownJoins, join.Locator)
	}
	return out, nil
}
