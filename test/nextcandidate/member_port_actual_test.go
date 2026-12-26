//go:build enbu_next_candidate

package nextcandidate_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nextmemberflow"
	"github.com/enbu-net/enbu/pkg/artifact/nextmemberlocal"
	"github.com/enbu-net/enbu/pkg/artifact/nextrepo"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/signing"
)

// The actual composite signer is owned by the synthetic device fixture.
// Each app operation gets its own counted handle with close accounting;
// this wrapper does not destroy the separate fixture owner's key.
type memberPortSigner struct {
	signing.Signer
	calls, closes *int
}

func (s *memberPortSigner) Sign(domain string, body []byte) ([]byte, error) {
	(*s.calls)++
	return s.Signer.Sign(domain, body)
}
func (s *memberPortSigner) Close() error { (*s.closes)++; return nil }

type memberPortTestFixture struct {
	f                          *taggedWorkspaceFixture
	b                          nexttrust.CandidateCreationBudget
	readerSigner, writerSigner signing.Signer
	readerPair                 *age.KeyPair
	readerID                   nextwire.DeviceID
	accessFor                  func(nextwire.DeviceID, *age.KeyPair) *nexttrust.CandidateScaleMemberPublicationAccess
	access                     func() *nexttrust.CandidateScaleMemberPublicationAccess
	scope                      func() *nextmemberflow.ScopeContext
	writesNow                  func() int
	counts                     func() (int, int)
	open                       func() *nextmemberlocal.Store
	service                    func(*nextmemberlocal.Store) *nextmemberflow.Service
	pendingLimit               int
}

func newMemberPortTestFixture(t *testing.T) *memberPortTestFixture {
	t.Helper()
	ctx := t.Context()
	f := newTaggedWorkspaceFixture(t)
	ownerSigner, ownerPair := device(t, 1)
	g, e := nextrepo.PrepareCandidateGenesis(ctx, ownerSigner, ownerPair.PublicKey, "synthetic owner", nextrepo.CandidateGenesisBudget{RecordBytes: recordLimit, PackBytes: recordLimit, TotalBytes: 8 << 20, Payload: f.budget.Payload})
	if e != nil {
		t.Fatal(e)
	}
	initial := &nexttrust.CandidateFixtureInput{Genesis: g.Genesis, Root: g.Root, Grant: g.Grant, Anchor: g.Anchor, Snapshot: g.Snapshot, Device: g.Device, Identity: ownerPair.Identity}
	f.seed(g.Bundles, []nexttrust.CandidateFixtureLocator{g.Root, g.Grant, g.Anchor, g.Snapshot, g.Coverage})
	f.bindControl(&g.Bundles[2], g.Anchor)
	prior, e := nexttrust.VerifyCandidateScaleGenesisAuthority(ctx, f.source(), initial, &g.Coverage, f.budget)
	if e != nil {
		t.Fatal(e)
	}
	b := nexttrust.CandidateCreationBudget{Fixture: f.budget, MaxMaterialBytes: 8 << 20, MaxChunks: 4, MaxPlanBytes: 16 << 20}
	b.Fixture.Material.MaxRequests = 6
	b.Fixture.Material.MaxChunks = 8
	mem, _, e := nexttrust.BuildCandidateFixtureReader(g.Bundles, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 5, MaxObjects: 64, MaxBytes: 8 << 20})
	if e != nil {
		t.Fatal(e)
	}
	created, e := nextrepo.PrepareCandidateCreation(ctx, mem, initial, ownerSigner, memberPortValue("initial artifact", []byte("initial data"), false), b)
	if e != nil {
		t.Fatal(e)
	}
	f.seed([]nexttrust.CandidateFixtureBundle{created.Bundle}, []nexttrust.CandidateFixtureLocator{created.Locator})
	// Each actual admitted participant has its own independent keypair.
	admit := func(marker byte, slot uint64, commits []nexttrust.CandidateFixtureLocator) (signing.Signer, *age.KeyPair, nextwire.DeviceID) {
		t.Helper()
		s, p := device(t, marker)
		j, e := nextrepo.PrepareCandidateJoinRequest(ctx, &nexttrust.CandidateJoinAuthority{Genesis: g.Genesis, Grant: g.Grant.Owner, RootWire: g.Bundles[0].Objects[0], GrantWire: g.Bundles[1].Objects[0], AuthorityCard: g.Bundles[1].Objects[1]}, s, p.PublicKey, "actual own member", f.budget)
		if e != nil {
			t.Fatal(e)
		}
		f.seed([]nexttrust.CandidateFixtureBundle{j.Bundle}, []nexttrust.CandidateFixtureLocator{j.Locator})
		in := &nexttrust.CandidateScaleAdmissionInput{Approval: nexttrust.CandidateReaderApproval{Join: j.Locator, ExpectedDevice: j.Device, ExpectedNonce: j.Nonce, Name: "actual own member"}, Slot: slot, Person: nextwire.PersonID{marker}, Commits: commits}
		cut, e := nextrepo.PrepareCandidateScaleAdmission(ctx, f.delta(), initial, prior, in, ownerSigner, nexttrust.CandidateFirstCutBudget(b))
		if e != nil {
			t.Fatal(e)
		}
		f.seedCut(cut)
		_, verified, e := nexttrust.VerifyCandidatePublishedScaleAdmission(ctx, f.delta(), initial, prior, in, &cut.Cut, f.budget)
		if e != nil || verified == nil {
			t.Fatal(e)
		}
		prior = verified
		return s, p, j.Device
	}
	readerSigner, readerPair, readerID := admit(205, 1, []nexttrust.CandidateFixtureLocator{created.Locator})
	writerSigner, pair, writerID := admit(206, 2, nil)
	before, e := prior.Value()
	if e != nil {
		t.Fatal(e)
	}
	chosen, e := nexttrust.SelectCandidateExistingDevice(ctx, f.delta(), initial, prior, writerID, b.Fixture)
	if e != nil || chosen == nil {
		t.Fatal(e)
	}
	promote := &nexttrust.CandidateScaleWriterPromotionInput{Expected: before, Target: *chosen}
	cut, e := nextrepo.PrepareCandidateScaleWriterPromotion(ctx, f.delta(), initial, prior, promote, ownerSigner, nexttrust.CandidateFirstCutBudget(b))
	if e != nil || cut == nil {
		t.Fatal(e)
	}
	f.seedCut(cut)
	prior, e = nexttrust.VerifyCandidatePublishedScaleWriterPromotion(ctx, f.delta(), initial, prior, promote, &cut.Cut, b.Fixture)
	if e != nil || prior == nil {
		t.Fatal(e)
	}
	accessFor := func(id nextwire.DeviceID, p *age.KeyPair) *nexttrust.CandidateScaleMemberPublicationAccess {
		t.Helper()
		w, e := nexttrust.NewCandidateScaleMemberWriterWitness(prior)
		if e != nil || w == nil {
			t.Fatal(e)
		}
		pin, e := prior.Value()
		if e != nil {
			t.Fatal(e)
		}
		return &nexttrust.CandidateScaleMemberPublicationAccess{Genesis: initial.Genesis, Root: initial.Root, Grant: initial.Grant, Witness: w, Expected: pin, Device: id, Identity: p.Identity}
	}
	access := func() *nexttrust.CandidateScaleMemberPublicationAccess { return accessFor(writerID, pair) }
	scope := func() *nextmemberflow.ScopeContext {
		n := 0
		for _, route := range f.routes {
			n += len(route.Retained)
		}
		return &nextmemberflow.ScopeContext{Access: access(), Bindings: f.bindings, Routes: f.routes, MaxRoutes: n}
	}
	f.r.mu.Lock()
	f.r.writable = true
	f.r.pending = make(map[string]string)
	f.r.mu.Unlock()
	pub := nextfixtureoci.LocalFixturePublicationBudget{Roots: f.oci, MaxBlobBytes: recordLimit, MaxPublishedBytes: 16 << 20, Mode: nextfixtureoci.ReuseUploadedBlobInOperation}
	writesNow := func() int { f.r.mu.Lock(); defer f.r.mu.Unlock(); return f.r.writes }
	counts := func() (int, int) { f.r.mu.Lock(); defer f.r.mu.Unlock(); return f.r.manifestReads, f.r.blobReads }
	dir := t.TempDir()
	open := func() *nextmemberlocal.Store {
		t.Helper()
		s, e := nextmemberlocal.Open(dir)
		if e != nil {
			t.Fatal(e)
		}
		return s
	}
	const pendingLimit = 16 << 20
	service := func(s *nextmemberlocal.Store) *nextmemberflow.Service {
		t.Helper()
		v, e := nextmemberflow.New(s, f.host, controlRepo, dataRepo, pub, b, pendingLimit)
		if e != nil {
			t.Fatal(e)
		}
		return v
	}

	return &memberPortTestFixture{f: f, b: b, readerSigner: readerSigner, writerSigner: writerSigner, readerPair: readerPair, readerID: readerID, accessFor: accessFor, access: access, scope: scope, writesNow: writesNow, counts: counts, open: open, service: service, pendingLimit: pendingLimit}
}
func TestCandidateAppMemberPortActual(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	fx := newMemberPortTestFixture(t)
	f, b := fx.f, fx.b
	readerSigner, writerSigner, readerPair, readerID := fx.readerSigner, fx.writerSigner, fx.readerPair, fx.readerID
	accessFor, access, scope := fx.accessFor, fx.access, fx.scope
	writesNow, counts := fx.writesNow, fx.counts
	open, service, pendingLimit := fx.open, fx.service, fx.pendingLimit
	store := open()
	defer func() { _ = store.Close() }()

	a := access()
	owner := app.NextCandidateMemberIdentity{Workspace: a.Expected.Workspace, Scope: a.Expected.Scope, Device: a.Device}
	pos := app.NextCandidateMemberPosition{Anchor: a.Expected.Anchor.Statement, Term: a.Expected.Term, Sequence: a.Expected.Sequence}
	known := make(map[nextwire.StatementID]nexttrust.CandidateFixtureLocator)
	resolverCalls, signerOpens, signerCalls, signerCloses := 0, 0, 0, 0
	var corruptRoute, failRuntime, differentAnchorEnvelope, differentMember bool
	runtime := func(context.Context) (*nextmemberflow.ScopeContext, error) {
		if failRuntime {
			return nil, errors.New("private locator and secret data marker")
		}
		c := scope()
		if differentAnchorEnvelope {
			c.Access.Expected.Anchor.Object = nextwire.ObjectID{88}
		}
		if differentMember {
			c.Access.Device = readerID
		}
		return c, nil
	}
	resolve := func(_ context.Context, _ *nextmemberflow.ScopeContext, id nextwire.StatementID) (*nexttrust.CandidateFixtureLocator, error) {
		resolverCalls++
		loc, ok := known[id]
		if !ok {
			return nil, errors.New("private locator and secret data marker")
		}
		if corruptRoute {
			loc.Owner.Statement = nextwire.StatementID{99}
		}
		return &loc, nil
	}
	signer := func(context.Context) (signing.Signer, error) {
		signerOpens++
		return &memberPortSigner{Signer: writerSigner, calls: &signerCalls, closes: &signerCloses}, nil
	}
	port := func(s *nextmemberlocal.Store) *app.NextCandidateMember {
		t.Helper()
		v, e := app.NewNextCandidateMember(service(s), owner, &a.Expected, runtime, resolve, signer)
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	p := port(store)
	create := func(name string, data []byte, blob bool) app.NextCandidateMemberEdit {
		v := memberPortValue(name, data, blob)
		return app.NextCandidateMemberEdit{Kind: app.NextCandidateMemberCreate, Value: &app.NextCandidateMemberValue{Metadata: v.Metadata, Data: v.Data, Blob: v.Blob}}
	}
	req := app.NextCandidateMemberBegin{Position: pos, Edits: []app.NextCandidateMemberEdit{create("first candidate app artifact", bytes.Repeat([]byte{0x53}, 8193), true), create("second candidate app artifact", []byte("private fixture payload"), false)}}
	writes := writesNow()
	// Real admitted but not promoted participant, correct own recipient
	// identity and signing key. Authorization must fail independently.
	readerScope := func(context.Context) (*nextmemberflow.ScopeContext, error) {
		c := scope()
		c.Access = accessFor(readerID, readerPair)
		return c, nil
	}
	readerCalls, readerCloses := 0, 0
	openReaderSigner := func(context.Context) (signing.Signer, error) {
		return &memberPortSigner{Signer: readerSigner, calls: &readerCalls, closes: &readerCloses}, nil
	}
	readerOwner := owner
	readerOwner.Device = readerID
	readPort, e := app.NewNextCandidateMember(service(store), readerOwner, &a.Expected, readerScope, resolve, openReaderSigner)
	if e != nil {
		t.Fatal(e)
	}
	if out, e := readPort.Begin(ctx, req); e == nil || apperr.CodeOf(e) != apperr.CodeAccessDenied || out.State != 0 || readerCalls != 0 || readerCloses != 1 || writes != writesNow() {
		t.Fatal("actual read-only member signed/wrote", out, e)
	}
	if _, e = store.Read(ctx); !errors.Is(e, nextmemberlocal.ErrNoMemberPending) {
		t.Fatal("reader staged pending", e)
	}
	differentMember = true
	if out, e := p.Begin(ctx, req); e == nil || out.State != 0 || signerOpens != 0 || writes != writesNow() {
		t.Fatal("different device accepted", out, e)
	}
	differentMember = false
	stale := req
	stale.Position.Sequence++
	if out, e := p.Begin(ctx, stale); e == nil || out.State != 0 || signerOpens != 0 || writes != writesNow() {
		t.Fatal("stale position began", out, e)
	}
	wrong := req
	wrong.Selected = []nextwire.StatementID{{22}}
	if out, e := p.Begin(ctx, wrong); e == nil || out.State != 0 || strings.Contains(e.Error(), "private locator") || signerOpens != 0 || writes != writesNow() {
		t.Fatal("bad resolver leaked or began", out, e)
	}
	failRuntime = true
	if out, e := p.Resume(ctx, pos); e == nil || out.State != 0 || strings.Contains(e.Error(), "private locator") || signerOpens != 0 || writes != writesNow() {
		t.Fatal("runtime error leaked or resumed", out, e)
	}
	failRuntime = false
	differentAnchorEnvelope = true
	if out, e := p.Begin(ctx, req); e == nil || out.State != 0 || signerOpens != 0 || writes != writesNow() {
		t.Fatal("same statement wrong envelope accepted", out, e)
	}
	differentAnchorEnvelope = false
	f.r.mu.Lock()
	f.r.dropNextBlob = true
	f.r.mu.Unlock()
	out, e := p.Begin(ctx, req)
	if e == nil || out.State != app.NextCandidateMemberPendingUnknown || len(out.Versions) != 0 || signerOpens != 1 || signerCalls != 2 || signerCloses != 1 {
		t.Fatal("partial app result", out, e)
	}
	j, e := json.Marshal(out)
	if e != nil || strings.Contains(string(j), "Locator") || strings.Contains(string(j), "private") || strings.Contains(string(j), "Root") {
		t.Fatal("unredacted result", e)
	}
	raw, e := store.Read(ctx)
	if e != nil || len(raw) == 0 {
		t.Fatal(e)
	}
	pending, e := nexttrust.RecoverCandidateMemberPending(ctx, f.delta(), scope().Access, raw, b, pendingLimit)
	if e != nil {
		t.Fatal(e)
	}
	prepared, e := pending.Prepared()
	if e != nil {
		t.Fatal(e)
	}
	bundle, loc, e := prepared.PublicationBundle()
	if e != nil {
		t.Fatal(e)
	}
	expect, e := prepared.Versions()
	if e != nil || len(expect) != 2 {
		t.Fatal(e)
	}
	root, e := nexttrust.EncodeCandidateOCIFixtureRoot(&bundle, &loc, f.oci)
	if e != nil {
		t.Fatal(e)
	}
	writes = writesNow()
	if out, e = p.Begin(ctx, req); e == nil || out.State != app.NextCandidateMemberConflict || len(out.Versions) != 0 || signerCalls != 2 || writes != writesNow() {
		t.Fatal("replacement Begin wrote or signed", out, e)
	}
	stalePos := pos
	stalePos.Anchor = nextwire.StatementID{47}
	if out, e = p.Resume(ctx, stalePos); e == nil || out.State != 0 || signerCalls != 2 || writes != writesNow() {
		t.Fatal("stale Resume wrote", out, e)
	}
	got, e := store.Read(ctx)
	if e != nil || !bytes.Equal(got, raw) {
		t.Fatal("pending changed", e)
	}
	if e = store.Close(); e != nil {
		t.Fatal(e)
	}
	store = open()
	p = port(store)
	opensBefore := signerOpens
	m0, b0 := counts()
	out, e = p.Resume(ctx, pos)
	m1, b1 := counts()
	if e != nil || out.State != app.NextCandidateMemberCompleted || len(out.Versions) != 2 || out.Versions[0] != expect[0] || out.Versions[1] != expect[1] || signerOpens != opensBefore || signerCalls != 2 {
		t.Fatal("fresh exact app Resume", out, e)
	}
	t.Logf("actual app Resume GET%d/%d, no signer acquisition", m1-m0, b1-b0)
	writes = writesNow()
	if out, e = p.Resume(ctx, pos); e != nil || out.State != app.NextCandidateMemberNoPending || len(out.Versions) != 0 || writes != writesNow() || signerOpens != opensBefore {
		t.Fatal("empty Resume", out, e)
	}
	f.bindings = append(f.bindings, root.Binding)
	known[loc.Owner.Statement] = loc
	edit := nexttrust.CandidateMemberEdit{Kind: nexttrust.CandidateMemberReplace, Artifact: expect[0].Artifact, Observed: []nextwire.VersionID{expect[0]}, Value: memberPortValue("candidate app replaced", []byte("new value"), false)}
	del := nexttrust.CandidateMemberEdit{Kind: nexttrust.CandidateMemberDelete, Artifact: expect[1].Artifact, Observed: []nextwire.VersionID{expect[1]}}
	second := app.NextCandidateMemberBegin{Position: pos, Selected: []nextwire.StatementID{loc.Owner.Statement}, Edits: []app.NextCandidateMemberEdit{{Kind: app.NextCandidateMemberReplace, Artifact: edit.Artifact, Observed: edit.Observed, Value: &app.NextCandidateMemberValue{Metadata: edit.Value.Metadata, Data: edit.Value.Data, Blob: edit.Value.Blob}}, {Kind: app.NextCandidateMemberDelete, Artifact: del.Artifact, Observed: del.Observed}}}
	corruptRoute = true
	if out, e = p.Begin(ctx, second); e == nil || out.State != 0 || signerOpens != opensBefore || writes != writesNow() {
		t.Fatal("wrong selected statement resolved", out, e)
	}
	corruptRoute = false
	dup := second
	dup.Selected = []nextwire.StatementID{loc.Owner.Statement, loc.Owner.Statement}
	if out, e = p.Begin(ctx, dup); e == nil || out.State != 0 || signerOpens != opensBefore || writes != writesNow() {
		t.Fatal("duplicate selected statement accepted", out, e)
	}
	m0, b0 = counts()
	out, e = p.Begin(ctx, second)
	m1, b1 = counts()
	if e != nil || out.State != app.NextCandidateMemberCompleted || len(out.Versions) != 2 || signerOpens != opensBefore+1 || signerCalls != 4 || signerCloses != signerOpens || resolverCalls < 3 {
		t.Fatal("second actual selected app edit", out, e)
	}
	t.Logf("actual app selected replace/delete Begin GET%d/%d, exact own 2 signatures, no raw locators in request/result", m1-m0, b1-b0)
}

func memberPortValue(name string, data []byte, blob bool) *nexttrust.CandidateCreationInput {
	return &nexttrust.CandidateCreationInput{Metadata: nextwire.Metadata{Name: name, MediaType: "application/octet-stream", Merge: nextwire.MergeOpaque, Tags: []string{}, Annotations: map[string]string{}}, Data: data, Blob: blob}
}
