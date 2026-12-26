//go:build enbu_next_candidate

package nextcandidate_test

import (
	"bytes"
	"context"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
	"time"

	agefile "filippo.io/age"
	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/artifact/nextissuancelocal"
	"github.com/enbu-net/enbu/pkg/artifact/nextrepo"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/clock"
	"github.com/enbu-net/enbu/pkg/signing"
)

type approvalPortFixture struct {
	readPin       func() (*nexttrust.CandidatePinState, error)
	f             *taggedWorkspaceFixture
	reader        *nexttrust.CandidateScaleAdmissionInput
	join          nexttrust.CandidateReaderApproval
	session       *nextissuancelocal.ScaleStatusSession
	wrongIdentity *nextissuancelocal.ScaleStatusSession
	foreignPrior  *nextissuancelocal.ScaleStatusSession
	stateDir      string
	fake          *clock.Fake
	port          *app.NextCandidateApprovalWorkspace
	freshPort     func() (*app.NextCandidateApprovalWorkspace, error)
	coldPort      func() (*app.NextCandidateApprovalWorkspace, error)
}

func newApprovalPortFixtureMode(t *testing.T, signed bool) *approvalPortFixture {
	t.Helper()
	ctx := t.Context()
	f := newTaggedWorkspaceFixture(t)
	s, p := device(t, 1)
	g, err := nextrepo.PrepareCandidateGenesis(ctx, s, p.PublicKey, "synthetic owner", nextrepo.CandidateGenesisBudget{RecordBytes: recordLimit, PackBytes: recordLimit, TotalBytes: 8 << 20, Payload: f.budget.Payload})
	if err != nil {
		t.Fatal(err)
	}
	initial := &nexttrust.CandidateFixtureInput{Genesis: g.Genesis, Root: g.Root, Grant: g.Grant, Anchor: g.Anchor, Snapshot: g.Snapshot, Device: g.Device, Identity: p.Identity}
	f.seed(g.Bundles, []nexttrust.CandidateFixtureLocator{g.Root, g.Grant, g.Anchor, g.Snapshot, g.Coverage})
	f.bindControl(&g.Bundles[2], g.Anchor)
	gen, err := nexttrust.VerifyCandidateScaleGenesisAuthority(ctx, f.source(), initial, &g.Coverage, f.budget)
	if err != nil {
		t.Fatal(err)
	}
	genPin, err := nexttrust.VerifyCandidateGenesisPin(ctx, f.source(), initial, &g.Coverage, f.budget)
	if err != nil {
		t.Fatal(err)
	}
	stateDir := t.TempDir()
	store := newApprovalFixtureStore(t, f, stateDir, signed, g.Bundles[1].Objects[1], s, initial)
	store.commit(genPin, gen, 0)
	mem, _, err := nexttrust.BuildCandidateFixtureReader(g.Bundles, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 5, MaxObjects: 64, MaxBytes: 8 << 20})
	if err != nil {
		t.Fatal(err)
	}
	created, err := nextrepo.PrepareCandidateCreation(ctx, mem, initial, s, &nexttrust.CandidateCreationInput{Metadata: nextwire.Metadata{Name: "synthetic artifact", MediaType: "application/octet-stream", Merge: nextwire.MergeOpaque, Tags: []string{}, Annotations: map[string]string{}}, Data: []byte("synthetic content")}, nexttrust.CandidateCreationBudget{Fixture: f.budget, MaxMaterialBytes: 8 << 20, MaxChunks: 4, MaxPlanBytes: 16 << 20})
	if err != nil {
		t.Fatal(err)
	}
	f.seed([]nexttrust.CandidateFixtureBundle{created.Bundle}, []nexttrust.CandidateFixtureLocator{created.Locator})
	reader := &nexttrust.CandidateScaleAdmissionInput{Approval: f.join(g, 2), Slot: 1, Person: nextwire.PersonID{2}, Commits: []nexttrust.CandidateFixtureLocator{created.Locator}}
	b := nexttrust.CandidateFirstCutBudget{Fixture: f.budget, MaxMaterialBytes: 8 << 20, MaxChunks: 4, MaxPlanBytes: 16 << 20}
	first, err := nextrepo.PrepareCandidateScaleAdmission(ctx, f.delta(), initial, gen, reader, s, b)
	if err != nil {
		t.Fatal(err)
	}
	f.seedCut(first)
	firstPin, prior, err := nexttrust.VerifyCandidatePublishedScaleAdmission(ctx, f.delta(), initial, gen, reader, &first.Cut, f.budget)
	if err != nil {
		t.Fatal(err)
	}
	store.commit(firstPin, prior, 1)
	join := f.join(g, 3)
	f.r.mu.Lock()
	f.r.writable = true
	f.r.pending = make(map[string]string)
	f.r.mu.Unlock()
	svc, err := store.service(false)
	if err != nil {
		t.Fatal(err)
	}
	access := nextissuancelocal.ScaleWorkspaceAccess{Initial: initial, Prior: prior, PriorRoutes: f.routes, MaxRoutes: 64}
	identity := func(_ context.Context) (*agefile.HybridIdentity, error) { return p.Identity, nil }
	session, err := nextissuancelocal.NewScaleStatusSession(svc, &access, f.budget, identity)
	if err != nil {
		t.Fatal(err)
	}
	fake := clock.NewFake()
	buildAppPort := func(session *nextissuancelocal.ScaleStatusSession) (*app.NextCandidateApprovalWorkspace, error) {
		return app.NewNextCandidateApprovalWorkspace(session, func(_ context.Context, id nextwire.StatementID) (*nexttrust.CandidateFixtureLocator, error) {
			return &join.Join, nil
		}, func(_ context.Context) (signing.Signer, error) {
			return signing.NewSoftwareSigner(bytes.Repeat([]byte{1}, signing.SoftwareSeedSize))
		}, fake, b, 128, 16<<20)
	}
	freshPort := func() (*app.NextCandidateApprovalWorkspace, error) { return buildAppPort(session) }
	initialClean := *initial
	initialClean.Identity = nil
	coldWitness := &nextissuancelocal.ScaleBootstrapWitness{Initial: initialClean, Coverage: g.Coverage, Steps: []nextissuancelocal.ScaleBootstrapStep{{Cut: first.Cut, Admission: reader}}, KnownJoins: []nexttrust.CandidateFixtureLocator{join.Join}, MaxRoutes: 256, MaxRetained: 128}
	coldPort := func() (*app.NextCandidateApprovalWorkspace, error) {
		coldService := svc
		if signed {
			var e error
			coldService, e = store.service(true)
			if e != nil {
				return nil, e
			}
		}
		rebuilt, err := coldService.ReconstructScaleStatusSession(ctx, coldWitness, f.budget, identity)
		if err != nil {
			return nil, err
		}
		return buildAppPort(rebuilt)
	}

	port, err := freshPort()
	if err != nil {
		t.Fatal(err)
	}
	_, wrongPair := device(t, 99)
	wrongIdentity, err := nextissuancelocal.NewScaleStatusSession(svc, &access, f.budget, func(context.Context) (*agefile.HybridIdentity, error) { return wrongPair.Identity, nil })
	if err != nil {
		t.Fatal(err)
	}

	oldAccess := access
	oldAccess.Prior = gen
	foreignPrior, err := nextissuancelocal.NewScaleStatusSession(svc, &oldAccess, f.budget, identity)
	if err != nil {
		t.Fatal(err)
	}
	return &approvalPortFixture{readPin: store.read, coldPort: coldPort, freshPort: freshPort, foreignPrior: foreignPrior, f: f, reader: reader, join: join, session: session, wrongIdentity: wrongIdentity, stateDir: stateDir, fake: fake, port: port}
}
func TestCandidateApprovalPortActualPartialRetry(t *testing.T) {
	t.Parallel()
	for _, mode := range approvalModes() {
		t.Run(mode.name, func(t *testing.T) {
			t.Parallel()
			checkCandidateApprovalPortActualPartialRetry(t, mode.signed)
		})
	}
}
func checkCandidateApprovalPortActualPartialRetry(t *testing.T, signed bool) {
	t.Helper()
	ctx := t.Context()
	x := newApprovalPortFixtureMode(t, signed)
	f, reader, join, session, fake, port := x.f, x.reader, x.join, x.session, x.fake, x.port

	ready, err := port.RecoveryStatus(ctx)
	if err != nil || ready.Phase != nextissuancelocal.ScaleApprovalReady || ready.Pending || ready.ReReviewRequired || ready.LocalGeneration != 2 {
		t.Fatal(ready, err)
	}
	if out, e := x.wrongIdentity.ApprovalRecovery(ctx); out != nil || e == nil {
		t.Fatal("unauthorized ready accepted", out, e)
	}
	getWrites := func() int { f.r.mu.Lock(); defer f.r.mu.Unlock(); return f.r.writes }
	page, err := port.RosterPage(ctx, 0, false)
	if err != nil || page.TotalPages != 1 || page.LocalGeneration != 2 || len(page.Choices) != 1 || page.Choices[0].Writer || len(page.Choices[0].Devices) != 1 || page.Choices[0].Devices[0] != reader.Approval.ExpectedDevice || page.Choices[0].Name != reader.Approval.Name {
		t.Fatal(page, err)
	}
	if _, err := port.RosterPage(ctx, 1, false); err == nil {
		t.Fatal("invalid roster page")
	}

	reviewAndSelect := func(pending bool) app.NextCandidateApprovalRequest {
		t.Helper()
		rev, e := port.Review(ctx, join.Join.Owner.Statement, pending)
		if e != nil {
			t.Fatal(e)
		}
		page, e := port.RosterPage(ctx, 0, pending)
		if e != nil || len(page.Choices) != 1 || len(page.Choices[0].Devices) != 1 {
			t.Fatal(page, e)
		}
		sel, e := port.Select(ctx, page.Choices[0].Devices[0], pending)
		if e != nil {
			t.Fatal(e)
		}
		if rev.Device != join.ExpectedDevice || rev.ComparisonCode != hex.EncodeToString(join.ExpectedNonce[:]) || sel.Person != reader.Person || sel.Slot != reader.Slot || sel.LocalGeneration != rev.LocalGeneration {
			t.Fatal("incorrect observed selection")
		}
		return app.NextCandidateApprovalRequest{ReviewToken: rev.Token, SelectionToken: sel.Token, ComparedCode: rev.ComparisonCode, DisplayName: rev.DisplayName, LocalGeneration: rev.LocalGeneration}
	}
	if _, err := port.Review(ctx, nextwire.StatementID{9}, false); err == nil {
		t.Fatal("wrong resolved Join accepted")
	}
	req := reviewAndSelect(false)
	bad := req
	bad.ComparedCode = "00"
	if _, err := port.Approve(ctx, bad); err == nil {
		t.Fatal("wrong comparison accepted")
	}
	bad = req
	bad.SelectionToken = bad.ReviewToken
	if _, err := port.Approve(ctx, bad); err == nil {
		t.Fatal("wrong operation token accepted")
	}
	bad = req
	bad.LocalGeneration++
	if _, err := port.Approve(ctx, bad); err == nil {
		t.Fatal("wrong generation accepted")
	}
	if _, err := port.Retry(ctx, req); err == nil {
		t.Fatal("normal token accepted for retry")
	}
	fake.Advance(5 * time.Minute)
	if _, err := port.Approve(ctx, req); err == nil {
		t.Fatal("expired approval accepted")
	}
	if getWrites() != 0 {
		t.Fatal("review or invalid approval wrote")
	}
	req = reviewAndSelect(false)
	f.r.mu.Lock()
	f.r.dropNextBlob = true
	f.r.mu.Unlock()
	if _, err := port.Approve(ctx, req); err == nil {
		t.Fatal("dropped blob accepted")
	}
	if getWrites() == 0 {
		t.Fatal("no real attempted publication")
	}
	before := getWrites()
	pendingState, err := port.RecoveryStatus(ctx)
	if err != nil || pendingState.Phase != nextissuancelocal.ScaleApprovalPendingReview || !pendingState.Pending || !pendingState.ReReviewRequired || pendingState.LocalPinAtPendingNext || pendingState.LocalGeneration != 2 {
		t.Fatal(pendingState, err)
	}
	if out, e := x.wrongIdentity.ApprovalRecovery(ctx); out != nil || e == nil {
		t.Fatal("unauthorized pending accepted", out, e)
	}
	if out, e := x.foreignPrior.ApprovalRecovery(ctx); out != nil || e == nil {
		t.Fatal("foreign pending prior accepted", out, e)
	}
	pendingPath := filepath.Join(x.stateDir, "next-candidate-issuance.cbor")
	wire, err := os.ReadFile(pendingPath)
	if err != nil {
		t.Fatal(err)
	}
	corrupt := bytes.Clone(wire)
	corrupt[0] ^= 1
	if err = os.WriteFile(pendingPath, corrupt, 0600); err != nil {
		t.Fatal(err)
	}
	if out, e := port.RecoveryStatus(ctx); out.Pending || e == nil {
		t.Fatal("corrupt pending falsely observed", out, e)
	}
	if err = os.WriteFile(pendingPath, wire, 0600); err != nil {
		t.Fatal(err)
	}
	if getWrites() != before {
		t.Fatal("recovery observation wrote remotely")
	}

	if _, err := port.Approve(ctx, req); err == nil || getWrites() != before {
		t.Fatal("duplicate token approved")
	}
	old, err := port.Status(ctx)
	if err != nil || old.Sequence != 1 || old.LocalGeneration != 2 || old.LiveVersions != 1 {
		t.Fatal(old, err)
	}
	if _, err := port.Review(ctx, join.Join.Owner.Statement, false); err == nil || getWrites() != before {
		t.Fatal("new approval offered while pending")
	}
	req = reviewAndSelect(true)
	bad = req
	bad.ComparedCode = ""
	if _, err := port.Retry(ctx, bad); err == nil || getWrites() != before {
		t.Fatal("wrong pending comparison approved")
	}
	if _, err := port.Approve(ctx, req); err == nil || getWrites() != before {
		t.Fatal("retry token approved as new operation")
	}
	done, err := port.Retry(ctx, req)
	if err != nil || done.Sequence != 2 || done.LocalGeneration != 3 || done.KeyGeneration != 3 || done.LiveVersions != 1 {
		t.Fatal(done, err)
	}
	if getWrites() <= before || f.r.accepted != 3 || f.r.dropNextBlob {
		t.Fatal("no exact completed publication")
	}
	before = getWrites()
	if _, err := port.Retry(ctx, req); err == nil || getWrites() != before {
		t.Fatal("duplicate completed retry accepted")
	}
	afterPage, err := port.RosterPage(ctx, 0, false)
	if err != nil || afterPage.LocalGeneration != 3 || len(afterPage.Choices) != 1 || len(afterPage.Choices[0].Devices) != 2 {
		t.Fatal(afterPage, err)
	}
	if out, e := session.RosterChoices(ctx, 0, false); out != nil || e == nil {
		t.Fatal("stale session roster page accepted", out, e)
	}
	ready, err = port.RecoveryStatus(ctx)
	if err != nil || ready.Phase != nextissuancelocal.ScaleApprovalReady || ready.Pending || ready.ReReviewRequired || ready.LocalGeneration != 3 {
		t.Fatal(ready, err)
	}
	if out, e := session.ApprovalRecovery(ctx); out != nil || e == nil {
		t.Fatal("stale local pin recovery accepted", out, e)
	}
	current, err := port.Status(ctx)
	if err != nil || current != done {
		t.Fatal(current, err)
	}
	persisted, e := x.readPin()
	if e != nil || persisted.Value.Sequence != 2 || persisted.LocalGeneration != 3 {
		t.Fatal("persisted exact candidate position differs", persisted, e)
	}

}
