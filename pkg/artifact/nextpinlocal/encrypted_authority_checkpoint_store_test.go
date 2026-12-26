package nextpinlocal

import (
	"bytes"
	"crypto/sha512"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextrepo"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/signing"
)

type routedStoreTestReceipts struct {
	pending, alternate, unsupported *nexttrust.VerifiedCandidateIssuance
	genesis, next                   *nexttrust.CandidatePinReceipt
	before, after                   *nexttrust.CandidateRoutedAuthorityCheckpoint
	card, wrongCard                 []byte
	incompatible                    [][]byte
	bindAfter                       func(artifact.Digest) (*nexttrust.CandidateRoutedAuthorityCheckpoint, error)
	reissuePrior                    func() (*nexttrust.CandidateRoutedAuthorityCheckpoint, error)
}

func actualRoutedStoreReceipts(t *testing.T) routedStoreTestReceipts {
	t.Helper()
	f := actualIssuanceFixture(t)
	ctx := t.Context()
	in := &f.input.Initial
	card := f.bundles[1].Objects[1]
	s, err := signing.NewSoftwareSigner(bytes.Repeat([]byte{77}, signing.SoftwareSeedSize))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	pair, err := age.GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	join, err := nextrepo.PrepareCandidateJoinRequest(ctx, &nexttrust.CandidateJoinAuthority{Genesis: in.Genesis, Grant: in.Grant.Owner, RootWire: f.bundles[0].Objects[0], GrantWire: f.bundles[1].Objects[0], AuthorityCard: card}, s, pair.PublicKey, "synthetic reader", f.budget)
	if err != nil {
		t.Fatal(err)
	}
	old := append(append([]nexttrust.CandidateFixtureBundle(nil), f.bundles...), join.Bundle)
	base := pinTestOCI(t, old)
	authority, err := nexttrust.VerifyCandidateScaleGenesisAuthority(ctx, base, in, &f.input.InitialCoverage, f.budget)
	if err != nil {
		t.Fatal(err)
	}
	routes := []nexttrust.CandidateDeltaControlBinding{{Full: in.Anchor, Owned: in.Anchor}}
	delta, err := nexttrust.NewCandidateDeltaFixtureReader(base, routes, 0)
	if err != nil {
		t.Fatal(err)
	}
	req := &nexttrust.CandidateScaleAdmissionInput{Approval: nexttrust.CandidateReaderApproval{Join: join.Locator, ExpectedDevice: join.Device, ExpectedNonce: join.Nonce, Name: "synthetic reader"}, Slot: 1, Person: nextwire.PersonID{77}, Commits: []nexttrust.CandidateFixtureLocator{f.input.Commit}}
	plan, err := nextrepo.PrepareCandidateScaleAdmission(ctx, delta, in, authority, req, f.signer, nexttrust.CandidateFirstCutBudget{Fixture: f.budget, MaxMaterialBytes: 1024, MaxChunks: 1, MaxPlanBytes: 4 << 20})
	if err != nil {
		t.Fatal(err)
	}
	retained := map[nextwire.ObjectID]nexttrust.CandidateFixtureLocator{}
	for _, raw := range f.bundles[2].Objects {
		retained[nextwire.ObjectID(sha512.Sum384(raw))] = in.Anchor
	}
	for _, raw := range plan.Bundles[0].Objects {
		delete(retained, nextwire.ObjectID(sha512.Sum384(raw)))
	}
	pending, err := nexttrust.PrepareCandidateScaleAdmissionIssuance(ctx, delta, in, authority, req, plan, retained, f.budget, 8<<20)
	if err != nil {
		t.Fatal(err)
	}
	other, err := nextrepo.PrepareCandidateScaleAdmission(ctx, delta, in, authority, req, f.signer, nexttrust.CandidateFirstCutBudget{Fixture: f.budget, MaxMaterialBytes: 1024, MaxChunks: 1, MaxPlanBytes: 4 << 20})
	if err != nil {
		t.Fatal(err)
	}
	otherRetained := map[nextwire.ObjectID]nexttrust.CandidateFixtureLocator{}
	for _, raw := range f.bundles[2].Objects {
		otherRetained[nextwire.ObjectID(sha512.Sum384(raw))] = in.Anchor
	}
	for _, raw := range other.Bundles[0].Objects {
		delete(otherRetained, nextwire.ObjectID(sha512.Sum384(raw)))
	}
	alt, err := nexttrust.PrepareCandidateScaleAdmissionIssuance(ctx, delta, in, authority, req, other, otherRetained, f.budget, 8<<20)
	if err != nil {
		t.Fatal(err)
	}
	routes = append(routes, nexttrust.CandidateDeltaControlBinding{Full: plan.Cut.Anchor, Owned: plan.Cut.Anchor, Retained: retained})
	all := append(append([]nexttrust.CandidateFixtureBundle(nil), old...), plan.Bundles...)
	nextDelta, err := nexttrust.NewCandidateDeltaFixtureReader(pinTestOCI(t, all), routes, len(retained))
	if err != nil {
		t.Fatal(err)
	}
	next, nextAuthority, err := nexttrust.VerifyCandidatePublishedScaleAdmission(ctx, nextDelta, in, authority, req, &plan.Cut, f.budget)
	if err != nil {
		t.Fatal(err)
	}
	p0, changed, err := nexttrust.ApplyCandidatePin(nil, f.genesis, 0)
	if err != nil || !changed {
		t.Fatal(p0, changed, err)
	}
	p1, changed, err := nexttrust.ApplyCandidatePin(p0, next, 1)
	if err != nil || !changed {
		t.Fatal(p1, changed, err)
	}
	access := &nexttrust.CandidatePinnedCheckpointAccess{Genesis: in.Genesis, Root: in.Root, Grant: in.Grant, Device: in.Device, Identity: in.Identity}
	before, err := nexttrust.PrepareCandidateRoutedAuthorityCheckpoint(ctx, p0, f.genesis, authority, delta, access, card, f.signer)
	if err != nil {
		t.Fatal(err)
	}
	after, err := nexttrust.PrepareCandidateRoutedAuthorityCheckpoint(ctx, p1, next, nextAuthority, nextDelta, access, card, f.signer)
	if err != nil {
		t.Fatal(err)
	}
	wrongCard, _, err := nextwire.EncodeDeviceCard(s.Public(), pair.PublicKey, f.budget.MaxRecordBytes)
	if err != nil {
		t.Fatal(err)
	}
	own, err := nexttrust.PrepareCandidateSignedLocalCheckpoint(p0, f.genesis, authority, card, f.signer)
	if err != nil {
		t.Fatal(err)
	}
	ownWire, err := own.Wire()
	if err != nil {
		t.Fatal(err)
	}
	v1Authority, err := nexttrust.PrepareCandidateEncryptedAuthorityCheckpoint(p0, f.genesis, authority, card, f.signer)
	if err != nil {
		t.Fatal(err)
	}
	v1Wire, err := v1Authority.Wire()
	if err != nil {
		t.Fatal(err)
	}
	bindAfter := func(digest artifact.Digest) (*nexttrust.CandidateRoutedAuthorityCheckpoint, error) {
		return nexttrust.PrepareCandidateRoutedAuthorityCheckpointForOutbox(ctx, p1, next, nextAuthority, nextDelta, access, card, f.signer, digest)
	}
	reissuePrior := func() (*nexttrust.CandidateRoutedAuthorityCheckpoint, error) {
		return nexttrust.PrepareCandidateRoutedAuthorityCheckpoint(ctx, p0, f.genesis, authority, delta, access, card, f.signer)
	}
	return routedStoreTestReceipts{genesis: f.genesis, next: next, before: before, after: after, card: card, wrongCard: wrongCard, incompatible: [][]byte{ownWire, v1Wire}, pending: pending, alternate: alt, unsupported: f.verified(t, f.authored(t)), bindAfter: bindAfter, reissuePrior: reissuePrior}
}
func openRoutedTestStore(t *testing.T, dir string) *EncryptedAuthorityCheckpointStore {
	t.Helper()
	s, err := OpenEncryptedAuthorityCheckpoint(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}
func routedWire(t *testing.T, c *nexttrust.CandidateRoutedAuthorityCheckpoint) []byte {
	t.Helper()
	raw, err := c.Wire()
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
func mustRoutedCommit(t *testing.T, s *EncryptedAuthorityCheckpointStore, receipt *nexttrust.CandidatePinReceipt, prepared *nexttrust.CandidateRoutedAuthorityCheckpoint, card []byte, expected uint64) {
	t.Helper()
	got, err := s.Commit(t.Context(), receipt, prepared, card, expected)
	if err != nil || !bytes.Equal(routedWire(t, got), routedWire(t, prepared)) {
		t.Fatal(err)
	}
}
func checkRoutedStore(t *testing.T, s *EncryptedAuthorityCheckpointStore, card []byte, want *nexttrust.CandidateRoutedAuthorityCheckpoint) {
	t.Helper()
	p, err := want.State()
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.Read(t.Context(), card, &p)
	if err != nil || !bytes.Equal(routedWire(t, got), routedWire(t, want)) {
		t.Fatal(err)
	}
}
func TestRoutedAuthorityCheckpointStoreExactCASAndAtomicReadback(t *testing.T) {
	t.Parallel()
	r := actualRoutedStoreReceipts(t)
	dir := t.TempDir()
	s := openRoutedTestStore(t, dir)
	ctx := t.Context()
	if got, e := s.Read(ctx, r.card, nil); got != nil || !errors.Is(e, ErrNoCandidatePin) {
		t.Fatal(got, e)
	}
	mustRoutedCommit(t, s, r.genesis, r.before, r.card, 0)
	checkRoutedStore(t, s, r.card, r.before)
	if got, e := s.Read(ctx, r.wrongCard, nil); got != nil || e == nil {
		t.Fatal("wrong actual device card read", got, e)
	}
	if got, e := s.Commit(ctx, r.next, r.after, r.wrongCard, 1); got != nil || e == nil {
		t.Fatal("wrong actual device card commit", got, e)
	}
	checkRoutedStore(t, s, r.card, r.before)
	if got, e := s.Commit(ctx, r.next, r.after, r.card, 0); got != nil || !errors.Is(e, nexttrust.ErrCandidatePinGeneration) {
		t.Fatal(got, e)
	}
	decoded, err := nexttrust.VerifyCandidateRoutedAuthorityCheckpoint(routedWire(t, r.after), r.card, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, e := s.Commit(ctx, r.next, decoded, r.card, 1); got != nil || e == nil {
		t.Fatal("decoded observation cannot commit", got, e)
	}
	if got, e := s.Commit(ctx, r.next, r.before, r.card, 1); got != nil || e == nil {
		t.Fatal("wrong prepared receipt", got, e)
	}
	stop := errors.New("synthetic before atomic rename")
	if got, e := s.commit(ctx, r.next, r.after, r.card, 1, &signedCheckpointHooks{beforeReplace: func() error { return stop }}); got != nil || !errors.Is(e, stop) {
		t.Fatal(got, e)
	}
	checkRoutedStore(t, s, r.card, r.before)
	pending := filepath.Join(dir, issuanceName)
	if e := os.WriteFile(pending, []byte("synthetic pending exists"), 0o600); e != nil {
		t.Fatal(e)
	}
	if got, e := s.Commit(ctx, r.next, r.after, r.card, 1); got != nil || !errors.Is(e, ErrCandidateIssuancePending) {
		t.Fatal(got, e)
	}
	checkRoutedStore(t, s, r.card, r.before)
	if e := os.Remove(pending); e != nil {
		t.Fatal(e)
	}
	mustRoutedCommit(t, s, r.next, r.after, r.card, 1)
	checkRoutedStore(t, s, r.card, r.after)
	// Idempotent exact same-position call performs no new signature or
	// write; it returns the same already verified local envelope.
	got, err := s.Commit(ctx, r.next, nil, r.card, 2)
	if err != nil || !bytes.Equal(routedWire(t, got), routedWire(t, r.after)) {
		t.Fatal(err)
	}
	old, _ := r.before.State()
	if got, e := s.Read(ctx, r.card, &old); got != nil || e == nil {
		t.Fatal("mismatched old expectation", got, e)
	}
	if got, e := s.Commit(ctx, r.genesis, r.before, r.card, 2); got != nil || !errors.Is(e, nexttrust.ErrCandidatePinRollback) {
		t.Fatal(got, e)
	}
}

func TestRoutedAuthorityCheckpointStoreRefusesV1AndPartialWithoutOverwrite(t *testing.T) {
	t.Parallel()
	r := actualRoutedStoreReceipts(t)
	ctx := t.Context()
	dir := t.TempDir()
	old := openTestPin(t, dir)
	mustCommitPin(t, old, r.genesis, 0)
	s := openRoutedTestStore(t, dir)
	path := filepath.Join(dir, pinName)
	v1, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got, e := s.Read(ctx, r.card, nil); got != nil || e == nil {
		t.Fatal("v1 accepted", got, e)
	}
	if got, e := s.Commit(ctx, r.next, r.after, r.card, 1); got != nil || e == nil {
		t.Fatal("v1 overwritten", got, e)
	}
	checkFileUnchanged(t, path, v1)
	dir = t.TempDir()
	s = openRoutedTestStore(t, dir)
	mustRoutedCommit(t, s, r.genesis, r.before, r.card, 0)
	path = filepath.Join(dir, pinName)
	raw := routedWire(t, r.before)
	signed := openSignedTestStore(t, dir)
	if got, e := signed.Read(ctx, r.card, nil); got != nil || e == nil {
		t.Fatal("own-read mode accepted admin checkpoint", got, e)
	}
	old = openTestPin(t, dir)
	if got, e := old.Read(ctx); got != nil || e == nil {
		t.Fatal("old mode accepted admin checkpoint", got, e)
	}
	tampered := bytes.Clone(raw)
	tampered[len(tampered)-1] ^= 1
	for _, corrupt := range append(r.incompatible, raw[:len(raw)-1], append(bytes.Clone(raw), 0), tampered) {
		if e := os.WriteFile(path, corrupt, 0o600); e != nil {
			t.Fatal(e)
		}
		if got, e := s.Read(ctx, r.card, nil); got != nil || e == nil {
			t.Fatal("partial accepted", got, e)
		}
		if got, e := s.Commit(ctx, r.next, r.after, r.card, 1); got != nil || e == nil {
			t.Fatal("partial overwritten", got, e)
		}
		checkFileUnchanged(t, path, corrupt)
	}
}

const routedCheckpointCrashMode = "ENBU_NEXT_CANDIDATE_ROUTED_PIN_CRASH"
const routedCheckpointCrashDir = "ENBU_NEXT_CANDIDATE_ROUTED_PIN_DIR"

func TestRoutedAuthorityCheckpointStoreActualProcessInterruption(t *testing.T) {
	t.Parallel()
	if mode := os.Getenv(routedCheckpointCrashMode); mode != "" {
		dir := os.Getenv(routedCheckpointCrashDir)
		r := actualRoutedStoreReceipts(t)
		s := openRoutedTestStore(t, dir)
		mustRoutedCommit(t, s, r.genesis, r.before, r.card, 0)
		want := r.before
		if mode == "after" {
			want = r.after
		}
		if err := os.WriteFile(filepath.Join(dir, "test-only-authority-card.cbor"), r.card, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "test-only-expected.cbor"), routedWire(t, want), 0o600); err != nil {
			t.Fatal(err)
		}
		if mode == "before" {
			_, err := s.commit(t.Context(), r.next, r.after, r.card, 1, &signedCheckpointHooks{beforeReplace: func() error { os.Exit(73); return nil }})
			t.Fatal("expected exit before atomic replacement", err)
		}
		if mode == "after" {
			_, err := s.commit(t.Context(), r.next, r.after, r.card, 1, &signedCheckpointHooks{afterReplace: func() error { os.Exit(74); return nil }})
			t.Fatal("expected exit after atomic replacement before readback", err)
		}
		t.Fatal("unexpected child mode")
	}
	for _, mode := range []string{"before", "after"} {
		dir := t.TempDir()
		cmd := exec.Command(os.Args[0], "-test.run=^TestRoutedAuthorityCheckpointStoreActualProcessInterruption$", "-test.count=1")
		cmd.Env = append(os.Environ(), routedCheckpointCrashMode+"="+mode, routedCheckpointCrashDir+"="+dir)
		out, err := cmd.CombinedOutput()
		var exited *exec.ExitError
		exitCode := 73
		seq, gen := uint64(0), uint64(1)
		if mode == "after" {
			exitCode = 74
			seq, gen = 1, 2
		}
		if !errors.As(err, &exited) || exited.ExitCode() != exitCode {
			t.Fatal(mode, err, string(out))
		}
		card, e := os.ReadFile(filepath.Join(dir, "test-only-authority-card.cbor"))
		if e != nil {
			t.Fatal(e)
		}
		want, e := os.ReadFile(filepath.Join(dir, "test-only-expected.cbor"))
		if e != nil {
			t.Fatal(e)
		}
		s := openRoutedTestStore(t, dir)
		got, e := s.Read(t.Context(), card, nil)
		if e != nil {
			t.Fatal(mode, e)
		}
		p, e := got.State()
		if e != nil || p.Value.Sequence != seq || p.LocalGeneration != gen || !bytes.Equal(routedWire(t, got), want) {
			t.Fatal(mode, p, e)
		}
	}
}
