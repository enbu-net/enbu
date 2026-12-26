package nexttrust

import (
	"bytes"
	"crypto/sha256"
	"crypto/sha512"
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func ordinarySelectionFixture() (CandidatePinValue, []CandidateFixtureLocator) {
	ref := nextwire.RecordRef{Statement: nextwire.StatementID{1}, Object: nextwire.ObjectID{2}}
	prior := CandidatePinValue{Workspace: nextwire.WorkspaceID{1}, Scope: nextwire.ScopeID{3}, Device: nextwire.DeviceID{4}, Root: ref, Grant: ref, Anchor: ref, Term: 1, Sequence: 1}
	locs := make([]CandidateFixtureLocator, 2)
	for i := range locs {
		owner := nextwire.RecordRef{Statement: nextwire.StatementID{byte(10 + i)}, Object: nextwire.ObjectID{byte(20 + i)}}
		locs[i] = CandidateFixtureLocator{Placement: CandidateFixtureData, Role: CandidateFixtureCommitRoot, Owner: owner, Root: fixtureRootAddress(CandidateFixtureCommitRoot, owner), Manifest: CandidateFixtureManifestID{byte(30 + i)}}
	}
	return prior, locs
}
func TestCandidateOrdinarySelectionExactCanonicalBinding(t *testing.T) {
	t.Parallel()
	prior, locs := ordinarySelectionFixture()
	b := ReplayBudget{MaxCommits: 2}
	sel, e := candidateOrdinarySelectionDigest([]CandidateFixtureLocator{locs[1], locs[0]}, &prior, b)
	if e != nil {
		t.Fatal(e)
	}
	raw, e := artifact.EncodeBounded([]any{"enbu.next.scale-ordinary.selection.v1", prior, locs}, candidateOrdinarySelectionLimit)
	if e != nil || sha512.Sum384(raw) != sel {
		t.Fatal("independent canonical transcript", e)
	}
	p := &CandidateIssuance{body: candidateIssuanceBody{Kind: candidateScaleOrdinaryIssuanceKind, Version: 5, Prior: prior}, ordinarySelection: sel}
	if e = candidateCheckOrdinaryPendingSelection(locs, &prior, p, b); e != nil {
		t.Fatal("exact selected order independent", e)
	}
	if e = candidateCheckOrdinaryPendingSelection(locs[:1], &prior, p, b); !errors.Is(e, ErrCandidateIssuanceConflict) {
		t.Fatal("subset", e)
	}
	changed := locs[1]
	changed.Manifest[0] ^= 1
	if e = candidateCheckOrdinaryPendingSelection([]CandidateFixtureLocator{locs[0], changed}, &prior, p, b); !errors.Is(e, ErrCandidateIssuanceConflict) {
		t.Fatal("other manifest", e)
	}
	changed = locs[1]
	changed.Owner.Object[0] ^= 1
	changed.Root = fixtureRootAddress(changed.Role, changed.Owner)
	if e = candidateCheckOrdinaryPendingSelection([]CandidateFixtureLocator{locs[0], changed}, &prior, p, b); !errors.Is(e, ErrCandidateIssuanceConflict) {
		t.Fatal("other envelope", e)
	}
	if _, e = candidateOrdinarySelectionDigest([]CandidateFixtureLocator{locs[1], changed}, &prior, b); !errors.Is(e, ErrCandidateIssuanceConflict) {
		t.Fatal("same statement different envelope", e)
	}
	for _, change := range []func(*CandidateFixtureLocator){func(v *CandidateFixtureLocator) { v.Root[0] ^= 1 }, func(v *CandidateFixtureLocator) { v.Placement = CandidateFixtureControl }, func(v *CandidateFixtureLocator) { v.Role = CandidateFixtureSnapshotRoot }, func(v *CandidateFixtureLocator) { v.Manifest = CandidateFixtureManifestID{} }, func(v *CandidateFixtureLocator) { v.Owner.Object = nextwire.ObjectID{} }} {
		other := locs[0]
		change(&other)
		if _, e = candidateOrdinarySelectionDigest([]CandidateFixtureLocator{other}, &prior, b); e == nil {
			t.Fatal("malformed locator accepted")
		}
	}
	changedPrior := prior
	changedPrior.Sequence++
	if e = candidateCheckOrdinaryPendingSelection(locs, &changedPrior, p, b); !errors.Is(e, ErrCandidateIssuanceConflict) {
		t.Fatal("other prior", e)
	}
	if _, e = candidateOrdinarySelectionDigest(locs, &prior, ReplayBudget{MaxCommits: 1}); !errors.Is(e, nextwire.ErrPayloadBudget) {
		t.Fatal("budget", e)
	}
	if _, e = candidateOrdinarySelectionDigest(make([]CandidateFixtureLocator, 4097), &prior, ReplayBudget{MaxCommits: 4097}); !errors.Is(e, nextwire.ErrPayloadBudget) {
		t.Fatal("local limit", e)
	}
	p.body.Kind, p.body.Version = candidateScaleIssuanceKind, 3
	if e = candidateCheckOrdinaryPendingSelection(locs, &prior, p, b); !errors.Is(e, ErrCandidateIssuanceConflict) {
		t.Fatal("wrong kind/version", e)
	}
}
func ordinaryPendingFixture(t *testing.T) (*CandidatePinValue, *CandidateCutPlan) {
	t.Helper()
	prior, _ := ordinarySelectionFixture()
	raw := []byte("synthetic signed-record bytes only for format tests")
	owner := nextwire.RecordRef{Statement: nextwire.StatementID{99}, Object: nextwire.ObjectID(sha256.Sum256(raw))}
	bundles := []CandidateFixtureBundle{{Role: CandidateFixtureAnchorControl, Owner: owner, Objects: [][]byte{raw}}, {Role: CandidateFixtureSnapshotRoot, Owner: owner, Objects: [][]byte{[]byte("synthetic snapshot bytes")}}, {Role: CandidateFixtureCoverageRoot, Owner: owner, Objects: [][]byte{[]byte("synthetic coverage bytes")}}}
	_, locs, e := BuildCandidateFixtureReader(bundles, CandidateFixtureReaderBudget{MaxRoots: 3, MaxObjects: 3, MaxBytes: 4096})
	if e != nil {
		t.Fatal(e)
	}
	return &prior, &CandidateCutPlan{Cut: CandidateFixtureCut{Anchor: locs[0], Snapshot: locs[1], Coverage: locs[2]}, Bundles: bundles}
}
func ordinaryLocalWire(t *testing.T, body any) []byte {
	t.Helper()
	raw, e := artifact.EncodeBounded(body, 4096-sha512.Size384)
	if e != nil {
		t.Fatal(e)
	}
	h := sha512.Sum384(raw)
	return append(h[:], raw...)
}

// Explicit transcript for the preexisting issuance body, rather than
// asking the new encoder to generate its own expected bytes.
func ordinaryExplicitLegacyBody(kind string, v uint64, prior *CandidatePinValue, plan *CandidateCutPlan) []any {
	next := *prior
	next.Sequence++
	next.Anchor = plan.Cut.Anchor.Owner
	roots := make([]any, len(plan.Bundles))
	for i, r := range plan.Bundles {
		roots[i] = []any{r.Role, r.Owner, r.Objects}
	}
	return []any{kind, v, *prior, next, roots}
}
func TestCandidateOrdinaryIssuanceV5WireIsolation(t *testing.T) {
	t.Parallel()
	prior, plan := ordinaryPendingFixture(t)
	kinds := []string{candidateIssuanceKind, candidateMembershipIssuanceKind, candidateScaleIssuanceKind, candidateScaleDeviceIssuanceKind}
	for i, kind := range kinds {
		v := uint64(i + 1)
		sel := candidateDeviceSelection{}
		if v == 4 {
			sel = candidateDeviceSelection{8}
		}
		p, e := encodeCandidateIssuanceWithSelection(plan, prior, 4096, kind, v, sel)
		if e != nil {
			t.Fatal(v, e)
		}
		var body any = ordinaryExplicitLegacyBody(kind, v, prior, plan)
		if v == 4 {
			body = []any{body, sel}
		}
		if !bytes.Equal(p.Wire(), ordinaryLocalWire(t, body)) || p.ordinarySelection != (candidateOrdinarySelection{}) {
			t.Fatal("legacy wire mismatch", v)
		}
	}
	_, locs := ordinarySelectionFixture()
	b := ReplayBudget{MaxCommits: 2}
	sel, e := candidateOrdinarySelectionDigest(locs, prior, b)
	if e != nil {
		t.Fatal(e)
	}
	p, e := encodeCandidateIssuanceWithSelections(plan, prior, 4096, candidateScaleOrdinaryIssuanceKind, 5, candidateDeviceSelection{}, sel)
	if e != nil || p == nil || !p.IsScaleOrdinary() || p.ordinarySelection != sel || p.selection != (candidateDeviceSelection{}) || !bytes.Equal(p.Wire(), ordinaryLocalWire(t, []any{ordinaryExplicitLegacyBody(candidateScaleOrdinaryIssuanceKind, 5, prior, plan), sel})) {
		t.Fatal("v5 independent wire", e)
	}
	// Valid recomputed corruption checksum does not make a malformed
	// kind/version/selection accepted. Decode still never authorizes.
	wrong := p.body
	wrong.Kind = candidateScaleDeviceIssuanceKind
	wrongV := p.body
	wrongV.Version = 4
	for _, body := range []any{[]any{wrong, sel}, []any{wrongV, sel}, []any{p.body, candidateOrdinarySelection{}}, p.body} {
		if decoded, e := DecodeCandidateIssuance(ordinaryLocalWire(t, body), 4096); decoded != nil || e == nil {
			t.Fatal("mixed v5 envelope accepted")
		}
	}
	// A changed nonzero selection with a recomputed checksum is a
	// syntactically valid observation, never the authorized selected set.
	changedSel := sel
	changedSel[0] ^= 1
	altered, e := DecodeCandidateIssuance(ordinaryLocalWire(t, []any{p.body, changedSel}), 4096)
	if e != nil || altered == nil {
		t.Fatal("syntactic observation", e)
	}
	if e = candidateCheckOrdinaryPendingSelection(locs, prior, altered, b); !errors.Is(e, ErrCandidateIssuanceConflict) {
		t.Fatal("changed digest treated as intent", e)
	}
	changed := p.Wire()
	changed[0] ^= 1
	if decoded, e := DecodeCandidateIssuance(changed, 4096); decoded != nil || e == nil {
		t.Fatal("checksum ignored")
	}
	// Structural extra control object, even with valid checksum, is not v5.
	extra := p.body
	extra.Roots = append([]candidateIssuanceRoot(nil), extra.Roots...)
	extra.Roots[0].Objects = append(append([][]byte(nil), extra.Roots[0].Objects...), []byte("extra"))
	if decoded, e := DecodeCandidateIssuance(ordinaryLocalWire(t, []any{extra, sel}), 4096); decoded != nil || !errors.Is(e, ErrCandidateIssuanceInventory) {
		t.Fatal("unconsumed control inventory", e)
	}
}

// ReencodeOrdinaryAsScaleAdmissionForTest constructs a syntactically
// valid old-mode pending wrapper for the exact same synthetic plan.
// It is not a verified issuance; cross-mode receipts must not match.
func ReencodeOrdinaryAsScaleAdmissionForTest(p *CandidateIssuance, limit int) (*CandidateIssuance, error) {
	if !p.IsScaleOrdinary() {
		return nil, artifact.ErrInvalid
	}
	body := p.body
	body.Kind, body.Version = candidateScaleIssuanceKind, 3
	raw, err := artifact.EncodeBounded(&body, limit-sha512.Size384)
	if err != nil {
		return nil, err
	}
	sum := sha512.Sum384(raw)
	return DecodeCandidateIssuance(append(sum[:], raw...), limit)
}
