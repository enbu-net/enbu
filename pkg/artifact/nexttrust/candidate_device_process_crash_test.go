package nexttrust_test

import (
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"testing"

	agefile "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nextissuancelocal"
	"github.com/enbu-net/enbu/pkg/artifact/nextpinlocal"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

const deviceCrashEnv = "ENBU_TEST_LOCAL_V4_PROCESS_CRASH"
const deviceCrashPipeLimit = 8 << 20

// All data and keys in this process fixture are generated synthetic
// test-only values. The synthetic authority identity is passed through
// an ephemeral stdin pipe only, never args/environment/disk/logs.
type candidateDeviceCrashRequest struct {
	Host, Dir                     string
	Identity                      string
	Initial                       nexttrust.CandidateFixtureInput
	Coverage                      nexttrust.CandidateFixtureLocator
	GenesisBindings, BaseBindings []nexttrust.CandidateOCIRootBinding
	FirstApproval                 nexttrust.CandidateScaleAdmissionInput
	FirstCut                      nexttrust.CandidateFixtureCut
	DeviceApproval                nexttrust.CandidateScaleDeviceAdmissionInput
	Routes                        []nexttrust.CandidateDeltaControlBinding
	Retained                      map[nextwire.ObjectID]nexttrust.CandidateFixtureLocator
	MaxRoutes                     int
	Fixture                       nexttrust.CandidateFixtureBudget
	Publication                   nextfixtureoci.LocalFixturePublicationBudget
	Pending                       []byte
}

func (r *candidateDeviceCrashRequest) reconstruct(t *testing.T) (*nextissuancelocal.ScaleDeviceAdmissionContext, *nexttrust.CandidateDeltaFixtureReader) {
	t.Helper()
	ctx := t.Context()
	identity, err := agefile.ParseHybridIdentity(r.Identity)
	if err != nil {
		t.Fatal("synthetic process identity parse failed")
	}
	r.Initial.Identity = identity
	genSource, err := nextfixtureoci.NewLocalReader(r.Host, testControlRepo, testDataRepo, r.GenesisBindings, r.Publication.Roots)
	if err != nil {
		t.Fatal(err)
	}
	gen, err := nexttrust.VerifyCandidateScaleGenesisAuthority(ctx, genSource, &r.Initial, &r.Coverage, r.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	source, err := nextfixtureoci.NewLocalReader(r.Host, testControlRepo, testDataRepo, r.BaseBindings, r.Publication.Roots)
	if err != nil {
		t.Fatal(err)
	}
	delta, err := nexttrust.NewCandidateDeltaFixtureReader(source, r.Routes, r.MaxRoutes)
	if err != nil {
		t.Fatal(err)
	}
	_, prior, err := nexttrust.VerifyCandidatePublishedScaleAdmission(ctx, delta, &r.Initial, gen, &r.FirstApproval, &r.FirstCut, r.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	req := &nextissuancelocal.ScaleDeviceAdmissionContext{Base: nextissuancelocal.ScaleAdmissionContext{Initial: &r.Initial, Prior: prior, PriorRoutes: r.Routes, Retained: r.Retained, MaxRoutes: r.MaxRoutes}, Admission: &r.DeviceApproval}
	return req, delta
}
func candidateDeviceCrashChild(t *testing.T) {
	t.Helper()
	raw, err := io.ReadAll(io.LimitReader(os.Stdin, deviceCrashPipeLimit+1))
	if err != nil || len(raw) > deviceCrashPipeLimit {
		t.Fatal("process input invalid")
	}
	var r candidateDeviceCrashRequest
	if err = artifact.DecodeBounded(raw, &r, deviceCrashPipeLimit); err != nil {
		t.Fatal("process input decode failed")
	}
	clear(raw)
	req, delta := r.reconstruct(t)
	pending, err := nexttrust.DecodeCandidateIssuance(r.Pending, 16<<20)
	if err != nil {
		t.Fatal(err)
	}
	verified, err := nexttrust.VerifyRecoveredCandidateScaleDeviceAdmissionIssuance(t.Context(), delta, &r.Initial, req.Base.Prior, req.Admission, pending, r.Retained, r.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	store, err := nextpinlocal.Open(r.Dir)
	if err != nil {
		t.Fatal(err)
	}
	svc, err := nextissuancelocal.NewMembership(store, r.Host, testControlRepo, testDataRepo, r.BaseBindings, r.Publication)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := svc.BeginScaleDeviceAdmission(t.Context(), verified, req, r.Fixture, 2); got != nil || err == nil {
		t.Fatal("expected publication interruption", got, err)
	}
	// The actual process exits without Close or releasing its local
	// store lock. Parent registry stays alive with partial publication.
	os.Exit(79)
}
func TestCandidateSamePersonV4ActualProcessInterruption(t *testing.T) {
	if os.Getenv(deviceCrashEnv) == "1" {
		candidateDeviceCrashChild(t)
		return
	}
	t.Parallel()
	ctx := t.Context()
	x := buildActualScaleOutboxFixture(t)
	first, retained, prepared := x.prepare(t)
	dir := t.TempDir()
	store, err := nextpinlocal.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.Commit(ctx, x.genesis, 0); err != nil {
		t.Fatal(err)
	}
	svc, err := nextissuancelocal.NewMembership(store, x.host, testControlRepo, testDataRepo, x.bindings, *x.budget)
	if err != nil {
		t.Fatal(err)
	}
	initial := &x.f.input.Initial
	req := &nextissuancelocal.ScaleAdmissionContext{Initial: initial, Prior: x.authority, Admission: x.input, PriorRoutes: []nexttrust.CandidateDeltaControlBinding{{Full: initial.Anchor, Owned: initial.Anchor}}, Retained: retained, MaxRoutes: len(retained)}
	firstResult, err := svc.BeginScaleAdmission(ctx, prepared, req, x.f.budget.Fixture, 1)
	if err != nil {
		t.Fatal(err)
	}
	current, err := firstResult.Receipt.ScaleAuthority()
	if err != nil {
		t.Fatal(err)
	}
	second := buildActualScaleSecondOutbox(t, x, first, retained, current, true)
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	wire, err := second.prepared.Wire()
	if err != nil {
		t.Fatal(err)
	}
	r := candidateDeviceCrashRequest{Host: x.host, Dir: dir, Identity: initial.Identity.String(), Initial: *initial, Coverage: x.f.input.InitialCoverage, GenesisBindings: x.bindings, BaseBindings: second.base, FirstApproval: *x.input, FirstCut: first.Cut, DeviceApproval: *second.deviceInput, Routes: second.routes, Retained: second.retained, MaxRoutes: len(retained) + len(second.retained), Fixture: x.f.budget.Fixture, Publication: *second.budget, Pending: wire}
	r.Initial.Identity = nil
	pipe, err := artifact.EncodeBounded(&r, deviceCrashPipeLimit)
	if err != nil {
		t.Fatal("encode synthetic process request failed")
	}
	defer clear(pipe)
	before := x.r.publicationCounts()
	x.r.mu.Lock()
	x.r.dropNextBlob = true
	x.r.mu.Unlock()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestCandidateSamePersonV4ActualProcessInterruption$", "-test.count=1")
	cmd.Env = append(os.Environ(), deviceCrashEnv+"=1")
	cmd.Stdin = bytes.NewReader(pipe)
	output, err := cmd.CombinedOutput()
	var exited *exec.ExitError
	if !errors.As(err, &exited) || exited.ExitCode() != 79 {
		t.Fatal("child did not exit at publication interruption", err, string(output))
	}
	after := x.r.publicationCounts()
	x.r.mu.Lock()
	dropped := !x.r.dropNextBlob
	x.r.mu.Unlock()
	if !dropped || after.posts <= before.posts || after.blobPuts <= before.blobPuts {
		t.Fatal("child did not reach actual interrupted upload")
	}
	store, err = nextpinlocal.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	if v, err := store.Read(ctx); err != nil || v.Value.Sequence != 1 || v.LocalGeneration != 2 {
		t.Fatal(v, err)
	}
	pending, err := store.ReadIssuance(ctx)
	if err != nil || !bytes.Equal(wire, pending.Wire()) {
		t.Fatal("pending exact bytes lost", err)
	}
	// Discard the prior/plan proof rather than relying on a process
	// receipt that cannot survive actual child death.
	x.authority = nil
	second.prepared = nil
	deviceReq, _ := r.reconstruct(t)
	svc, err = nextissuancelocal.NewMembership(store, x.host, testControlRepo, testDataRepo, second.base, *second.budget)
	if err != nil {
		t.Fatal(err)
	}
	out, err := svc.ResumeScaleDeviceAdmission(ctx, deviceReq, x.f.budget.Fixture, 2)
	if err != nil || out.Pin.Value.Anchor != second.plan.Cut.Anchor.Owner || out.Pin.Value.Sequence != 2 || out.Pin.LocalGeneration != 3 {
		t.Fatal(out, err)
	}
	if _, err = store.ReadIssuance(ctx); !errors.Is(err, nextpinlocal.ErrNoCandidateIssuance) {
		t.Fatal(err)
	}
	t.Log("actual subprocess exited without store Close after local partial publication, exact v4 pending recovered and seq2 committed by fresh proof")
}
