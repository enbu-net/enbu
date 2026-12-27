//go:build enbu_next_candidate

package nextcandidate_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nextmemberflow"
	"github.com/enbu-net/enbu/pkg/artifact/nextmemberlocal"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/signing"
)

// Real bounded reader; no large plaintext backing buffer and explicit
// assertion that the operation borrows (does not close) its source.
type memberStreamReader struct {
	left, read    uint64
	value         byte
	calls, closes int
	fail          bool
}

func (r *memberStreamReader) Read(p []byte) (int, error) {
	r.calls++
	if r.fail {
		return 0, errors.New("private input reader path and payload")
	}
	if r.left == 0 {
		return 0, io.EOF
	}
	n := int(min(uint64(len(p)), r.left))
	for i := range p[:n] {
		p[i] = r.value
	}
	r.left -= uint64(n)
	r.read += uint64(n)
	return n, nil
}
func (r *memberStreamReader) Close() error { r.closes++; return nil }

func streamPortValue(name string, n uint64, r io.Reader) *app.NextCandidateStreamedMemberValue {
	return &app.NextCandidateStreamedMemberValue{Metadata: memberPortValue(name, nil, true).Metadata, Size: n, Reader: r}
}
func streamPortCreate(name string, n uint64, r io.Reader) app.NextCandidateStreamedMemberEdit {
	return app.NextCandidateStreamedMemberEdit{Kind: app.NextCandidateMemberCreate, Value: streamPortValue(name, n, r)}
}
func assertStreamPort(t *testing.T, out app.NextCandidateStreamedMemberResult, e error, state app.NextCandidateStreamedMemberState, code apperr.Code) {
	t.Helper()
	if out.State != state || (e == nil) != (code == "") || e != nil && apperr.CodeOf(e) != code {
		t.Fatal("streamed app state", out, e, code)
	}
	j, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	if e != nil {
		j = append(j, []byte(e.Error())...)
	}
	for _, secret := range []string{"private", "Locator", "Manifest", "Version", "Reader", "Key", "Root"} {
		if bytes.Contains(j, []byte(secret)) {
			t.Fatal("unsafe app output")
		}
	}
}

type streamPortOracle struct {
	wire     []byte
	binding  nexttrust.CandidateOCIRootBinding
	versions []nextwire.VersionID
	packs    []nexttrust.CandidateStreamedMaterialDescriptor
}

func actualStreamPortOracle(t *testing.T, fx *memberPortTestFixture, store *nextmemberlocal.StreamStore, b nexttrust.CandidateCreationBudget) *streamPortOracle {
	t.Helper()
	out := &streamPortOracle{}
	a := fx.access()
	input := &nexttrust.CandidateScaleMemberWriterInput{Genesis: a.Genesis, Root: a.Root, Grant: a.Grant, Witness: a.Witness, Expected: a.Expected, Device: a.Device, Identity: a.Identity}
	e := store.Run(t.Context(), func(session *nextmemberlocal.StreamSession) error {
		var e error
		out.wire, e = session.ReadIntent(t.Context())
		if e != nil {
			return e
		}
		v, e := nexttrust.RecoverCandidateStreamedIntent(t.Context(), fx.f.delta(), input, out.wire, session, b, fx.f.oci, 1<<20)
		if e != nil {
			return e
		}
		out.packs, e = v.MaterialDescriptors()
		if e != nil {
			return e
		}
		p, e := v.Reopened()
		if e != nil {
			return e
		}
		out.versions, e = p.Versions()
		if e != nil {
			return e
		}
		out.binding, _, e = p.Manifest()
		return e
	})
	if e != nil {
		t.Fatal("actual staged intent oracle", e)
	}
	return out
}
func verifyStreamPortRemote(t *testing.T, fx *memberPortTestFixture, out *streamPortOracle, b nexttrust.CandidateCreationBudget) {
	t.Helper()
	a := fx.access()
	input := &nexttrust.CandidateScaleMemberWriterInput{Genesis: a.Genesis, Root: a.Root, Grant: a.Grant, Witness: a.Witness, Expected: a.Expected, Device: a.Device, Identity: a.Identity}
	tr, e := nextfixtureoci.NewLocalReadTransport(fx.f.host, controlRepo, dataRepo)
	if e != nil {
		t.Fatal(e)
	}
	p, e := nexttrust.RecoverPublishedCandidateStreamedCompletion(t.Context(), tr, fx.f.delta(), input, out.wire, b, fx.f.oci, 1<<20)
	if e != nil || p == nil || !p.MatchesIntent(out.wire) {
		t.Fatal("actual remote stream oracle", e)
	}
	binding, e := p.Binding()
	if e != nil || binding != out.binding {
		t.Fatal("actual binding", e)
	}
}
func checkStreamPortRetained(t *testing.T, store *nextmemberlocal.StreamStore, want *streamPortOracle, maxPack int) {
	t.Helper()
	e := store.Run(t.Context(), func(s *nextmemberlocal.StreamSession) error {
		raw, e := s.ReadIntent(t.Context())
		if e != nil {
			return e
		}
		if !bytes.Equal(raw, want.wire) {
			t.Fatal("pending replaced")
		}
		for _, d := range want.packs {
			p, e := s.ReadMaterial(t.Context(), d.Object, maxPack)
			if e != nil {
				return e
			}
			if uint64(len(p)) != d.WireBytes || nextwire.ObjectID(sha256.Sum256(p)) != d.Object {
				t.Fatal("staged pack changed")
			}
		}
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
}

func TestCandidateAppStreamedMemberPortActual(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	fx := newMemberPortTestFixture(t)
	f := fx.f
	b := fx.b
	maxPack := int(nextwire.MaterialChunkBytes) + 512
	// Explicit synthetic workload only, not production defaults.
	b.MaxChunks = 8
	b.MaxMaterialBytes = 16 << 20
	b.MaxPlanBytes = 32 << 20
	b.Fixture.MaxPackBytes = maxPack
	b.Fixture.Material.MaxPackBytes = maxPack
	b.Fixture.Material.MaxChunks = 16
	b.Fixture.Material.MaxFetchedBytes = 32 << 20
	b.Fixture.Material.MaxRequests = 12
	pub := nextfixtureoci.LocalFixturePublicationBudget{Roots: f.oci, MaxBlobBytes: maxPack, MaxPublishedBytes: 32 << 20, Mode: nextfixtureoci.ReuseUploadedBlobInOperation}
	open := func(dir string) *nextmemberlocal.StreamStore {
		t.Helper()
		s, e := nextmemberlocal.OpenStreamStore(dir, nextmemberlocal.StreamBudget{MaxPacks: 8, MaxPackBytes: maxPack, MaxIntentBytes: 1 << 20, MaxStorageBytes: 64 << 20})
		if e != nil {
			t.Fatal(e)
		}
		return s
	}
	service := func(s *nextmemberlocal.StreamStore) *nextmemberflow.StreamedService {
		t.Helper()
		v, e := nextmemberflow.NewStreamedService(s, f.host, controlRepo, dataRepo, pub, b, 1<<20)
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	a := fx.access()
	owner := app.NextCandidateMemberIdentity{Workspace: a.Expected.Workspace, Scope: a.Expected.Scope, Device: a.Device}
	pos := app.NextCandidateMemberPosition{Anchor: a.Expected.Anchor.Statement, Term: a.Expected.Term, Sequence: a.Expected.Sequence}
	known := map[nextwire.StatementID]nexttrust.CandidateFixtureLocator{}
	opens, signs, closes, resolverCalls := 0, 0, 0, 0
	var runtimeFail, differentEnvelope, differentMember, corruptRoute, signerFail bool
	runtime := func(context.Context) (*nextmemberflow.ScopeContext, error) {
		if runtimeFail {
			return nil, errors.New("private runtime locator key path")
		}
		c := fx.scope()
		if differentEnvelope {
			c.Access.Expected.Anchor.Object = nextwire.ObjectID{99}
		}
		if differentMember {
			c.Access.Device = fx.readerID
		}
		return c, nil
	}
	resolve := func(_ context.Context, _ *nextmemberflow.ScopeContext, id nextwire.StatementID) (*nexttrust.CandidateFixtureLocator, error) {
		resolverCalls++
		loc, ok := known[id]
		if !ok {
			return nil, errors.New("private resolver locator key path")
		}
		if corruptRoute {
			loc.Owner.Statement = nextwire.StatementID{98}
		}
		return &loc, nil
	}
	signer := func(context.Context) (signing.Signer, error) {
		opens++
		v := &memberPortSigner{Signer: fx.writerSigner, calls: &signs, closes: &closes}
		if signerFail {
			return v, errors.New("private signer key error")
		}
		return v, nil
	}
	makePort := func(s *nextmemberlocal.StreamStore) *app.NextCandidateStreamedMember {
		t.Helper()
		p, e := app.NewNextCandidateStreamedMember(service(s), owner, &a.Expected, runtime, resolve, signer)
		if e != nil {
			t.Fatal(e)
		}
		return p
	}
	dir := t.TempDir()
	s := open(dir)
	defer func() { _ = s.Close() }()
	p := makePort(s)
	initWrites := fx.writesNow()
	out, e := p.Resume(ctx, pos)
	assertStreamPort(t, out, e, app.NextCandidateStreamedNoPending, "")
	if opens != 0 || resolverCalls != 0 || fx.writesNow() != initWrites {
		t.Fatal("empty Resume acquired signer or wrote")
	}

	n := nextwire.MaterialChunkBytes + 33
	r1 := &memberStreamReader{left: n, value: 0x41}
	r2 := &memberStreamReader{left: 8193, value: 0x42}
	req := app.NextCandidateStreamedMemberBegin{Position: pos, Edits: []app.NextCandidateStreamedMemberEdit{streamPortCreate("synthetic streamed first", n, r1), streamPortCreate("synthetic streamed second", 8193, r2)}}

	// Actual independent admitted reader cannot use its own key to sign
	// a streamed write. Role denial may leave uncertain staging state,
	// so retain that state rather than assert cleanup/absence.
	readerOwner := owner
	readerOwner.Device = fx.readerID
	readerCalls, readerCloses := 0, 0
	readerPort, e := app.NewNextCandidateStreamedMember(service(s), readerOwner, &a.Expected, func(context.Context) (*nextmemberflow.ScopeContext, error) {
		c := fx.scope()
		c.Access = fx.accessFor(fx.readerID, fx.readerPair)
		return c, nil
	}, resolve, func(context.Context) (signing.Signer, error) {
		return &memberPortSigner{Signer: fx.readerSigner, calls: &readerCalls, closes: &readerCloses}, nil
	})
	if e != nil {
		t.Fatal(e)
	}
	out, e = readerPort.Begin(ctx, req)
	assertStreamPort(t, out, e, app.NextCandidateStreamedStageUncertain, apperr.CodeAccessDenied)
	if readerCalls != 0 || readerCloses != 1 || r1.calls != 0 || r2.calls != 0 || fx.writesNow() != initWrites {
		t.Fatal("reader role signed/read/wrote")
	}
	deny := func(in app.NextCandidateStreamedMemberBegin, code apperr.Code) {
		t.Helper()
		out, e := p.Begin(ctx, in)
		assertStreamPort(t, out, e, 0, code)
		if opens != 0 || r1.calls != 0 || r2.calls != 0 || fx.writesNow() != initWrites {
			t.Fatal("preflight consumed reader/signer/write")
		}
	}
	differentMember = true
	deny(req, apperr.CodeConflict)
	differentMember = false
	differentEnvelope = true
	deny(req, apperr.CodeConflict)
	differentEnvelope = false
	stale := req
	stale.Position.Sequence++
	deny(stale, apperr.CodeConflict)
	wrong := req
	wrong.Selected = []nextwire.StatementID{{81}}
	deny(wrong, apperr.CodeUnavailable)
	wrong.Selected = []nextwire.StatementID{{81}, {81}}
	deny(wrong, apperr.CodeInvalidArgument)
	malformed := req
	malformed.Edits = []app.NextCandidateStreamedMemberEdit{{Kind: app.NextCandidateMemberDelete}}
	deny(malformed, apperr.CodeInvalidArgument)
	runtimeFail = true
	out, e = p.Resume(ctx, pos)
	assertStreamPort(t, out, e, 0, apperr.CodeUnavailable)
	runtimeFail = false
	if opens != 0 || fx.writesNow() != initWrites {
		t.Fatal("failed runtime changed state")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	out, e = p.Begin(cancelled, req)
	assertStreamPort(t, out, e, 0, apperr.CodeUnavailable)
	out, e = p.Resume(cancelled, pos)
	assertStreamPort(t, out, e, 0, apperr.CodeUnavailable)
	if opens != 0 || r1.calls != 0 || r2.calls != 0 || fx.writesNow() != initWrites {
		t.Fatal("cancelled operation side effect")
	}

	// Inject an actual registry blob loss after upload acknowledgement;
	// exact local signed pending and all encrypted Packs survive.
	f.r.mu.Lock()
	f.r.dropNextBlob = true
	f.r.mu.Unlock()
	m0, b0 := fx.counts()
	out, e = p.Begin(ctx, req)
	m1, b1 := fx.counts()
	assertStreamPort(t, out, e, app.NextCandidateStreamedPendingUnknown, apperr.CodeUnavailable)
	if opens != 1 || signs != 2 || closes != 1 || r1.read != n || r2.read != 8193 || r1.closes != 0 || r2.closes != 0 {
		t.Fatal("actual borrowed stream/signature counts")
	}
	first := actualStreamPortOracle(t, fx, s, b)
	if len(first.versions) != 2 || len(first.packs) != 3 {
		t.Fatal("first actual staged shape")
	}
	t.Logf("actual streamed app first partial GET%d/%d, two creates three Packs, two own signatures", m1-m0, b1-b0)

	writes := fx.writesNow()
	blocker := &memberStreamReader{left: 1, value: 9}
	out, e = p.Begin(ctx, app.NextCandidateStreamedMemberBegin{Position: pos, Edits: []app.NextCandidateStreamedMemberEdit{streamPortCreate("competing", 1, blocker)}})
	assertStreamPort(t, out, e, app.NextCandidateStreamedConflict, apperr.CodeConflict)
	if blocker.calls != 0 || signs != 2 || closes != opens || fx.writesNow() != writes {
		t.Fatal("competing Begin side effect")
	}
	out, e = p.Resume(ctx, stale.Position)
	assertStreamPort(t, out, e, 0, apperr.CodeConflict)
	checkStreamPortRetained(t, s, first, maxPack)
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
	s = open(dir)
	p = makePort(s)
	priorOpens, priorResolvers, priorReads := opens, resolverCalls, r1.calls+r2.calls
	m0, b0 = fx.counts()
	out, e = p.Resume(ctx, pos)
	m1, b1 = fx.counts()
	assertStreamPort(t, out, e, app.NextCandidateStreamedPublishedPendingRetained, "")
	if opens != priorOpens || resolverCalls != priorResolvers || r1.calls+r2.calls != priorReads {
		t.Fatal("fresh Resume reused signer/reader/resolver")
	}
	t.Logf("actual fresh streamed app Resume GET%d/%d, signerless/readerless", m1-m0, b1-b0)
	checkStreamPortRetained(t, s, first, maxPack)
	verifyStreamPortRemote(t, fx, first, b)
	writes = fx.writesNow()
	out, e = p.Resume(ctx, pos)
	assertStreamPort(t, out, e, app.NextCandidateStreamedAlreadyPublishedPendingRetained, "")
	if opens != priorOpens || resolverCalls != priorResolvers || fx.writesNow() != writes {
		t.Fatal("idempotent Resume wrote")
	}
	checkStreamPortRetained(t, s, first, maxPack)
	f.bindings = append(f.bindings, first.binding)
	known[first.binding.Locator.Owner.Statement] = first.binding.Locator

	// Separate candidate store for actual selected mixed edit; the first
	// remains unchanged with its intentional retained pending.
	secondDir := t.TempDir()
	s2 := open(secondDir)
	defer func() { _ = s2.Close() }()
	p2 := makePort(s2)
	rep := &memberStreamReader{left: 129, value: 0x53}
	add := &memberStreamReader{left: n, value: 0x54}
	mixed := app.NextCandidateStreamedMemberBegin{Position: pos, Selected: []nextwire.StatementID{first.binding.Locator.Owner.Statement}, Edits: []app.NextCandidateStreamedMemberEdit{
		{Kind: app.NextCandidateMemberReplace, Artifact: first.versions[0].Artifact, Observed: []nextwire.VersionID{first.versions[0]}, Value: streamPortValue("actual replacement", 129, rep)},
		{Kind: app.NextCandidateMemberDelete, Artifact: first.versions[1].Artifact, Observed: []nextwire.VersionID{first.versions[1]}},
		streamPortCreate("actual new binary", n, add),
	}}
	corruptRoute = true
	out, e = p2.Begin(ctx, mixed)
	assertStreamPort(t, out, e, 0, apperr.CodeInvalidArgument)
	corruptRoute = false
	if rep.calls != 0 || add.calls != 0 || opens != priorOpens || fx.writesNow() != writes {
		t.Fatal("mismatched resolver used Reader/sign/write")
	}
	f.r.mu.Lock()
	f.r.dropNextBlob = true
	f.r.mu.Unlock()
	m0, b0 = fx.counts()
	out, e = p2.Begin(ctx, mixed)
	m1, b1 = fx.counts()
	assertStreamPort(t, out, e, app.NextCandidateStreamedPendingUnknown, apperr.CodeUnavailable)
	if rep.read != 129 || add.read != n || rep.closes != 0 || add.closes != 0 || signs != 4 || closes != opens {
		t.Fatal("actual mixed stream/signatures")
	}
	second := actualStreamPortOracle(t, fx, s2, b)
	if len(second.versions) != 3 || len(second.packs) != 3 || second.versions[0].Artifact != first.versions[0].Artifact || second.versions[1].Artifact != first.versions[1].Artifact {
		t.Fatal("actual mixed version shape")
	}
	t.Logf("actual streamed app mixed partial GET%d/%d, replace/delete/create selected real root", m1-m0, b1-b0)
	checkStreamPortRetained(t, s2, second, maxPack)
	if e = s2.Close(); e != nil {
		t.Fatal(e)
	}
	s2 = open(secondDir)
	p2 = makePort(s2)
	priorOpens, priorResolvers, priorReads = opens, resolverCalls, rep.calls+add.calls
	m0, b0 = fx.counts()
	out, e = p2.Resume(ctx, pos)
	m1, b1 = fx.counts()
	assertStreamPort(t, out, e, app.NextCandidateStreamedPublishedPendingRetained, "")
	if opens != priorOpens || resolverCalls != priorResolvers || rep.calls+add.calls != priorReads || signs != 4 {
		t.Fatal("mixed Resume reacquired input")
	}
	t.Logf("actual fresh mixed Resume GET%d/%d, signerless/readerless", m1-m0, b1-b0)
	checkStreamPortRetained(t, s2, second, maxPack)
	verifyStreamPortRemote(t, fx, second, b)
	checkStreamPortRetained(t, s, first, maxPack)

	// Unavailable signer handle is closed exactly once; no one-shot
	// Reader has been consumed and no raw key detail reaches the app.
	deniedReader := &memberStreamReader{left: 1}
	priorOpens = opens
	priorCloses := closes
	writes = fx.writesNow()
	signerFail = true
	unavailable := open(t.TempDir())
	out, e = makePort(unavailable).Begin(ctx, app.NextCandidateStreamedMemberBegin{Position: pos, Edits: []app.NextCandidateStreamedMemberEdit{streamPortCreate("unavailable signer", 1, deniedReader)}})
	assertStreamPort(t, out, e, 0, apperr.CodeIdentityUnavailable)
	signerFail = false
	if e = unavailable.Close(); e != nil {
		t.Fatal(e)
	}
	if opens != priorOpens+1 || closes != priorCloses+1 || signs != 4 || deniedReader.calls != 0 || fx.writesNow() != writes {
		t.Fatal("failed signer side effect")
	}

	// Actual length and reader errors must not sign/publish and cannot
	// expose private reader errors. Separate dirs avoid implying that
	// an uncertain local stage is clean.
	writes = fx.writesNow()
	for _, bad := range []*memberStreamReader{{left: 1}, {left: 3}, {left: 2, fail: true}} {
		sb := open(t.TempDir())
		pb := makePort(sb)
		out, e = pb.Begin(ctx, app.NextCandidateStreamedMemberBegin{Position: pos, Edits: []app.NextCandidateStreamedMemberEdit{streamPortCreate("invalid length", 2, bad)}})
		if e == nil || out.State != app.NextCandidateStreamedStageUncertain || strings.Contains(e.Error(), "private") || signs != 4 || fx.writesNow() != writes || bad.closes != 0 {
			t.Fatal("bad reader signed/wrote or leaked", out, e)
		}
		if e = sb.Close(); e != nil {
			t.Fatal(e)
		}
	}
}
