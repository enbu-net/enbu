package nexttrust

import "github.com/enbu-net/enbu/pkg/artifact"

// CandidateAttachRoutedJoinForTest extends the checked local resolver
// only with an explicit newly published synthetic Join root. Existing
// authoring still independently checks the actual signed Join, exact
// selection and current authority. No discovery or product API.
func CandidateAttachRoutedJoinForTest(r *CandidateRoutedAuthorityReopen, join CandidateOCIRootBinding) (*CandidateDeltaFixtureReader, error) {
	if r == nil || !r.Authority.valid() || r.Reader == nil || r.Reader.source == nil || join.Locator.Role != CandidateFixtureJoinRequest {
		return nil, artifact.ErrInvalid
	}
	if err := candidateValidateScaleRoutes(r.Reader, r.Authority.proof, nil); err != nil {
		return nil, err
	}
	old := r.Reader.source
	roots := make([]CandidateOCIRootBinding, 0, len(old.bindings)+1)
	for loc, id := range old.bindings {
		roots = append(roots, CandidateOCIRootBinding{Locator: loc, Manifest: id})
	}
	roots = append(roots, join)
	base, err := NewCandidateFixtureOCIReader(old.transport, roots, old.budget)
	if err != nil {
		return nil, err
	}
	routes := make([]CandidateDeltaControlBinding, 0, len(r.Authority.proof.owners))
	for _, loc := range r.Authority.proof.owners {
		routes = append(routes, r.Reader.byFull[loc])
	}
	return NewCandidateDeltaFixtureReader(base, routes, candidateLocalAuthorityRouteLimit)
}

// CandidateAttachRoutedCutForTest is the fixture-only continuation
// after explicit publication, not receipt acceptance.
func CandidateAttachRoutedCutForTest(r *CandidateRoutedAuthorityReopen, source *CandidateDeltaFixtureReader, cut *CandidateFixtureCut, published []CandidateOCIRootBinding, retained CandidateScaleRetainedRoutes) (*CandidateDeltaFixtureReader, error) {
	if r == nil || !r.Authority.valid() || source == nil || source.source == nil || cut == nil || len(published) != 3 {
		return nil, artifact.ErrInvalid
	}
	if err := candidateValidateScaleRoutes(source, r.Authority.proof, nil); err != nil {
		return nil, err
	}
	old := source.source
	roots := make([]CandidateOCIRootBinding, 0, len(old.bindings)+3)
	for loc, id := range old.bindings {
		roots = append(roots, CandidateOCIRootBinding{Locator: loc, Manifest: id})
	}
	roots = append(roots, published...)
	budget := old.budget
	// Explicit synthetic test budget for the newly published roots.
	budget.MaxRoots += 3
	base, err := NewCandidateFixtureOCIReader(old.transport, roots, budget)
	if err != nil {
		return nil, err
	}
	routes := make([]CandidateDeltaControlBinding, 0, len(r.Authority.proof.owners)+1)
	for _, loc := range r.Authority.proof.owners {
		routes = append(routes, source.byFull[loc])
	}
	routes = append(routes, CandidateDeltaControlBinding{Full: cut.Anchor, Owned: cut.Anchor, Retained: retained})
	return NewCandidateDeltaFixtureReader(base, routes, candidateLocalAuthorityRouteLimit)
}
