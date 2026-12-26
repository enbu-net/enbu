package nextpinlocal

import (
	"bytes"
	"crypto/sha512"
	"errors"
	"github.com/enbu-net/enbu/pkg/artifact"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
)

func mustRoutedStage(t *testing.T, s *EncryptedAuthorityCheckpointStore, r *routedStoreTestReceipts) []byte {
	t.Helper()
	p, err := s.StageIssuance(t.Context(), r.pending, r.card, 1)
	if err != nil {
		t.Fatal(err)
	}
	want, err := r.pending.Wire()
	if err != nil || !bytes.Equal(p.Wire(), want) {
		t.Fatal(err)
	}
	return want
}
func checkRoutedPending(t *testing.T, s *EncryptedAuthorityCheckpointStore, card, want []byte) {
	t.Helper()
	p, err := s.ReadIssuance(t.Context(), card)
	if err != nil || !bytes.Equal(p.Wire(), want) {
		t.Fatal("pending differs", err)
	}
}

func TestRoutedAuthorityCheckpointIssuanceStageCompleteAndCleanupRetry(t *testing.T) {
	t.Parallel()
	r := actualRoutedStoreReceipts(t)
	dir := t.TempDir()
	s := openRoutedTestStore(t, dir)
	ctx := t.Context()
	mustRoutedCommit(t, s, r.genesis, r.before, r.card, 0)
	if got, e := s.StageIssuance(ctx, r.pending, r.card, 0); got != nil || !errors.Is(e, nexttrust.ErrCandidatePinGeneration) {
		t.Fatal(got, e)
	}
	if got, e := s.StageIssuance(ctx, r.pending, r.wrongCard, 1); got != nil || e == nil {
		t.Fatal(got, e)
	}
	stop := errors.New("interrupted stage before replace")
	if got, e := s.stageIssuance(ctx, r.pending, r.card, 1, func() error { return stop }); got != nil || !errors.Is(e, stop) {
		t.Fatal(got, e)
	}
	if got, e := s.ReadIssuance(ctx, r.card); got != nil || !errors.Is(e, ErrNoCandidateIssuance) {
		t.Fatal(got, e)
	}
	pending := mustRoutedStage(t, s, &r)
	recovery, err := s.ReadRecovery(ctx, r.card)
	if err != nil {
		t.Fatal(err)
	}
	r.after, err = r.bindAfter(recovery.Digest)
	if err != nil {
		t.Fatal(err)
	}
	if same := mustRoutedStage(t, s, &r); !bytes.Equal(same, pending) {
		t.Fatal("non-idempotent stage")
	}
	if got, e := s.StageIssuance(ctx, r.alternate, r.card, 1); got != nil || !errors.Is(e, nexttrust.ErrCandidateIssuanceConflict) {
		t.Fatal(got, e)
	}
	// Neither a missing receipt (unknown outcome) nor a different valid
	// receipt nor decoded local state may authorize completion.
	if got, e := s.CompleteIssuance(ctx, nil, nil, r.card, 1); got != nil || !errors.Is(e, nexttrust.ErrCandidateIssuanceConflict) {
		t.Fatal(got, e)
	}
	if got, e := s.CompleteIssuance(ctx, r.genesis, r.before, r.card, 1); got != nil || !errors.Is(e, nexttrust.ErrCandidateIssuanceConflict) {
		t.Fatal(got, e)
	}
	decoded, err := nexttrust.VerifyCandidateRoutedAuthorityCheckpoint(routedWire(t, r.after), r.card, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, e := s.CompleteIssuance(ctx, r.next, decoded, r.card, 1); got != nil || e == nil {
		t.Fatal("decoded observation completion", got, e)
	}
	if got, e := s.CompleteIssuance(ctx, r.next, r.after, r.wrongCard, 1); got != nil || e == nil {
		t.Fatal("wrong identity", got, e)
	}
	if got, e := s.CompleteIssuance(ctx, r.next, r.after, r.card, 0); got != nil || !errors.Is(e, nexttrust.ErrCandidatePinGeneration) {
		t.Fatal(got, e)
	}
	checkRoutedStore(t, s, r.card, r.before)
	checkRoutedPending(t, s, r.card, pending)
	stop = errors.New("interrupted before signed state replacement")
	if got, e := s.completeIssuance(ctx, r.next, r.after, r.card, 1, &signedCheckpointHooks{beforeReplace: func() error { return stop }}); got != nil || !errors.Is(e, stop) {
		t.Fatal(got, e)
	}
	checkRoutedStore(t, s, r.card, r.before)
	checkRoutedPending(t, s, r.card, pending)
	stop = errors.New("interrupted after signed state replacement")
	if got, e := s.completeIssuance(ctx, r.next, r.after, r.card, 1, &signedCheckpointHooks{afterReplace: func() error { return stop }}); got != nil || !errors.Is(e, stop) {
		t.Fatal(got, e)
	}
	checkRoutedStore(t, s, r.card, r.after)
	checkRoutedPending(t, s, r.card, pending)

	// Fresh local store from exact durable next state, pending still
	// present. Actual independent receipt must match, and no new
	// signature or pin update is needed just for exact cleanup.
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s = openRoutedTestStore(t, dir)
	if got, e := s.CompleteIssuance(ctx, r.genesis, r.before, r.card, 2); got != nil || !errors.Is(e, nexttrust.ErrCandidateIssuanceConflict) {
		t.Fatal(got, e)
	}
	if got, e := s.CompleteIssuance(ctx, r.next, nil, r.card, 1); got != nil || !errors.Is(e, nexttrust.ErrCandidatePinGeneration) {
		t.Fatal(got, e)
	}
	checkRoutedPending(t, s, r.card, pending)
	got, err := s.CompleteIssuance(ctx, r.next, nil, r.card, 2)
	if err != nil || !bytes.Equal(routedWire(t, got), routedWire(t, r.after)) {
		t.Fatal(err)
	}
	if got, e := s.ReadIssuance(ctx, r.card); got != nil || !errors.Is(e, ErrNoCandidateIssuance) {
		t.Fatal(got, e)
	}
	got, err = s.CompleteIssuance(ctx, r.next, nil, r.card, 2)
	if err != nil || !bytes.Equal(routedWire(t, got), routedWire(t, r.after)) {
		t.Fatal(err)
	}
	if got, e := s.CompleteIssuance(ctx, r.genesis, nil, r.card, 2); got != nil || !errors.Is(e, ErrNoCandidateIssuance) {
		t.Fatal(got, e)
	}
}
func TestRoutedAuthorityCheckpointIssuanceWrongOperationPendingNotConsumed(t *testing.T) {
	t.Parallel()
	r := actualRoutedStoreReceipts(t)
	s := openRoutedTestStore(t, t.TempDir())
	ctx := t.Context()
	mustRoutedCommit(t, s, r.genesis, r.before, r.card, 0)
	alt, err := s.StageIssuance(ctx, r.alternate, r.card, 1)
	if err != nil {
		t.Fatal(err)
	}
	if got, e := s.CompleteIssuance(ctx, r.next, r.after, r.card, 1); got != nil || !errors.Is(e, nexttrust.ErrCandidateIssuanceConflict) {
		t.Fatal("different signed pending operation consumed", got, e)
	}
	checkRoutedStore(t, s, r.card, r.before)
	checkRoutedPending(t, s, r.card, alt.Wire())
}

const routedIssuanceCrashMode = "ENBU_NEXT_CANDIDATE_ROUTED_ISSUANCE_CRASH"
const routedIssuanceCrashDir = "ENBU_NEXT_CANDIDATE_ROUTED_ISSUANCE_DIR"

func TestRoutedAuthorityCheckpointIssuanceActualProcessInterruption(t *testing.T) {
	t.Parallel()
	if mode := os.Getenv(routedIssuanceCrashMode); mode != "" {
		dir := os.Getenv(routedIssuanceCrashDir)
		r := actualRoutedStoreReceipts(t)
		s := openRoutedTestStore(t, dir)
		mustRoutedCommit(t, s, r.genesis, r.before, r.card, 0)
		pending, e := r.pending.Wire()
		if e != nil {
			t.Fatal(e)
		}
		priorState, e := r.before.State()
		if e != nil {
			t.Fatal(e)
		}
		wrapper, e := encodeRoutedPending(pending, routedWire(t, r.before), &priorState)
		if e != nil {
			t.Fatal(e)
		}
		r.after, e = r.bindAfter(artifact.Digest(sha512.Sum384(wrapper)))
		if e != nil {
			t.Fatal(e)
		}
		want := r.before
		if mode == "after" || mode == "cleanup-after" {
			want = r.after
		}
		for name, raw := range map[string][]byte{
			"test-only-authority-card.cbor":   r.card,
			"test-only-expected-state.cbor":   routedWire(t, want),
			"test-only-expected-pending.cbor": pending,
			"test-only-expected-wrapper.cbor": wrapper,
		} {
			if err := os.WriteFile(filepath.Join(dir, name), raw, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if mode == "stage-before" {
			_, err := s.stageIssuance(t.Context(), r.pending, r.card, 1, func() error { os.Exit(71); return nil })
			t.Fatal("expected actual process death before stage replace", err)
		}
		mustRoutedStage(t, s, &r)
		if mode == "stage-after" {
			os.Exit(72)
		}
		if mode == "cleanup-after" {
			if _, err := s.CompleteIssuance(t.Context(), r.next, r.after, r.card, 1); err != nil {
				t.Fatal(err)
			}
			os.Exit(75)
		}
		if mode == "before" {
			_, err := s.completeIssuance(t.Context(), r.next, r.after, r.card, 1, &signedCheckpointHooks{beforeReplace: func() error { os.Exit(73); return nil }})
			t.Fatal("expected actual process death before replace", err)
		}
		if mode == "after" {
			_, err := s.completeIssuance(t.Context(), r.next, r.after, r.card, 1, &signedCheckpointHooks{afterReplace: func() error { os.Exit(74); return nil }})
			t.Fatal("expected actual process death after replace, before cleanup", err)
		}
		t.Fatal("unexpected child mode")
	}
	for _, mode := range []string{"stage-before", "stage-after", "before", "after", "cleanup-after"} {
		dir := t.TempDir()
		cmd := exec.Command(os.Args[0], "-test.run=^TestRoutedAuthorityCheckpointIssuanceActualProcessInterruption$", "-test.count=1")
		cmd.Env = append(os.Environ(), routedIssuanceCrashMode+"="+mode, routedIssuanceCrashDir+"="+dir)
		out, err := cmd.CombinedOutput()
		var exited *exec.ExitError
		exitCode := 73
		seq, gen := uint64(0), uint64(1)
		switch mode {
		case "stage-before":
			exitCode = 71
		case "stage-after":
			exitCode = 72
		case "after":
			exitCode = 74
			seq, gen = 1, 2
		case "cleanup-after":
			exitCode = 75
			seq, gen = 1, 2
		}
		if !errors.As(err, &exited) || exited.ExitCode() != exitCode {
			t.Fatal(mode, err, string(out))
		}
		card, e := os.ReadFile(filepath.Join(dir, "test-only-authority-card.cbor"))
		if e != nil {
			t.Fatal(e)
		}
		want, e := os.ReadFile(filepath.Join(dir, "test-only-expected-state.cbor"))
		if e != nil {
			t.Fatal(e)
		}
		pending, e := os.ReadFile(filepath.Join(dir, "test-only-expected-pending.cbor"))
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
		if mode == "stage-before" || mode == "cleanup-after" {
			if p, e := s.ReadIssuance(t.Context(), card); p != nil || !errors.Is(e, ErrNoCandidateIssuance) {
				t.Fatal(mode, p, e)
			}
		} else {
			checkRoutedPending(t, s, card, pending)
			wrapper, e := os.ReadFile(filepath.Join(dir, "test-only-expected-wrapper.cbor"))
			if e != nil {
				t.Fatal(e)
			}
			checkFileUnchanged(t, filepath.Join(dir, issuanceName), wrapper)
		}
	}
}

func TestRoutedAuthorityCheckpointIssuanceRefusesUnsupportedActualPlan(t *testing.T) {
	t.Parallel()
	r := actualRoutedStoreReceipts(t)
	dir := t.TempDir()
	s := openRoutedTestStore(t, dir)
	ctx := t.Context()
	mustRoutedCommit(t, s, r.genesis, r.before, r.card, 0)
	if got, e := s.StageIssuance(ctx, r.unsupported, r.card, 1); got != nil || !errors.Is(e, nexttrust.ErrHandoverUnsupported) {
		t.Fatal("non-scale staged", got, e)
	}
	if got, e := s.ReadIssuance(ctx, r.card); got != nil || !errors.Is(e, ErrNoCandidateIssuance) {
		t.Fatal(got, e)
	}
	raw, e := r.unsupported.Wire()
	if e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(dir, issuanceName)
	if e = os.WriteFile(path, raw, 0o600); e != nil {
		t.Fatal(e)
	}
	if got, e := s.ReadIssuance(ctx, r.card); got != nil || e == nil {
		t.Fatal(got, e)
	}
	if got, e := s.CompleteIssuance(ctx, r.next, r.after, r.card, 1); got != nil || e == nil {
		t.Fatal("foreign pending consumed", got, e)
	}
	if got, e := s.StageIssuance(ctx, r.pending, r.card, 1); got != nil || e == nil {
		t.Fatal("foreign pending overwritten", got, e)
	}
	checkFileUnchanged(t, path, raw)
	checkRoutedStore(t, s, r.card, r.before)
}
