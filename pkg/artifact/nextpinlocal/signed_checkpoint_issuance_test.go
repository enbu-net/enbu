package nextpinlocal

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
)

func mustSignedStage(t *testing.T, s *SignedCheckpointStore, r *signedStoreTestReceipts) []byte {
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
func checkSignedPending(t *testing.T, s *SignedCheckpointStore, want []byte) {
	t.Helper()
	p, err := s.ReadIssuance(t.Context())
	if err != nil || !bytes.Equal(p.Wire(), want) {
		t.Fatal("pending differs", err)
	}
}

func TestSignedCheckpointIssuanceStageCompleteAndCleanupRetry(t *testing.T) {
	t.Parallel()
	r := actualSignedStoreReceipts(t)
	dir := t.TempDir()
	s := openSignedTestStore(t, dir)
	ctx := t.Context()
	mustSignedCommit(t, s, r.genesis, r.before, r.card, 0)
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
	if got, e := s.ReadIssuance(ctx); got != nil || !errors.Is(e, ErrNoCandidateIssuance) {
		t.Fatal(got, e)
	}
	pending := mustSignedStage(t, s, &r)
	if same := mustSignedStage(t, s, &r); !bytes.Equal(same, pending) {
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
	decoded, err := nexttrust.VerifyCandidateSignedLocalCheckpoint(checkpointWire(t, r.after), r.card, nil)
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
	checkSignedStore(t, s, r.card, r.before)
	checkSignedPending(t, s, pending)
	stop = errors.New("interrupted before signed state replacement")
	if got, e := s.completeIssuance(ctx, r.next, r.after, r.card, 1, &signedCheckpointHooks{beforeReplace: func() error { return stop }}); got != nil || !errors.Is(e, stop) {
		t.Fatal(got, e)
	}
	checkSignedStore(t, s, r.card, r.before)
	checkSignedPending(t, s, pending)
	stop = errors.New("interrupted after signed state replacement")
	if got, e := s.completeIssuance(ctx, r.next, r.after, r.card, 1, &signedCheckpointHooks{afterReplace: func() error { return stop }}); got != nil || !errors.Is(e, stop) {
		t.Fatal(got, e)
	}
	checkSignedStore(t, s, r.card, r.after)
	checkSignedPending(t, s, pending)

	// Fresh local store from exact durable next state, pending still
	// present. Actual independent receipt must match, and no new
	// signature or pin update is needed just for exact cleanup.
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s = openSignedTestStore(t, dir)
	if got, e := s.CompleteIssuance(ctx, r.genesis, r.before, r.card, 2); got != nil || !errors.Is(e, nexttrust.ErrCandidateIssuanceConflict) {
		t.Fatal(got, e)
	}
	if got, e := s.CompleteIssuance(ctx, r.next, nil, r.card, 1); got != nil || !errors.Is(e, nexttrust.ErrCandidatePinGeneration) {
		t.Fatal(got, e)
	}
	checkSignedPending(t, s, pending)
	got, err := s.CompleteIssuance(ctx, r.next, nil, r.card, 2)
	if err != nil || !bytes.Equal(checkpointWire(t, got), checkpointWire(t, r.after)) {
		t.Fatal(err)
	}
	if got, e := s.ReadIssuance(ctx); got != nil || !errors.Is(e, ErrNoCandidateIssuance) {
		t.Fatal(got, e)
	}
	got, err = s.CompleteIssuance(ctx, r.next, nil, r.card, 2)
	if err != nil || !bytes.Equal(checkpointWire(t, got), checkpointWire(t, r.after)) {
		t.Fatal(err)
	}
	if got, e := s.CompleteIssuance(ctx, r.genesis, nil, r.card, 2); got != nil || !errors.Is(e, ErrNoCandidateIssuance) {
		t.Fatal(got, e)
	}
}
func TestSignedCheckpointIssuanceWrongOperationPendingNotConsumed(t *testing.T) {
	t.Parallel()
	r := actualSignedStoreReceipts(t)
	s := openSignedTestStore(t, t.TempDir())
	ctx := t.Context()
	mustSignedCommit(t, s, r.genesis, r.before, r.card, 0)
	alt, err := s.StageIssuance(ctx, r.alternate, r.card, 1)
	if err != nil {
		t.Fatal(err)
	}
	if got, e := s.CompleteIssuance(ctx, r.next, r.after, r.card, 1); got != nil || !errors.Is(e, nexttrust.ErrCandidateIssuanceConflict) {
		t.Fatal("different signed pending operation consumed", got, e)
	}
	checkSignedStore(t, s, r.card, r.before)
	checkSignedPending(t, s, alt.Wire())
}

const signedIssuanceCrashMode = "ENBU_NEXT_CANDIDATE_SIGNED_ISSUANCE_CRASH"
const signedIssuanceCrashDir = "ENBU_NEXT_CANDIDATE_SIGNED_ISSUANCE_DIR"

func TestSignedCheckpointIssuanceActualProcessInterruption(t *testing.T) {
	t.Parallel()
	if mode := os.Getenv(signedIssuanceCrashMode); mode != "" {
		dir := os.Getenv(signedIssuanceCrashDir)
		r := actualSignedStoreReceipts(t)
		s := openSignedTestStore(t, dir)
		mustSignedCommit(t, s, r.genesis, r.before, r.card, 0)
		pending := mustSignedStage(t, s, &r)
		want := r.before
		if mode == "after" {
			want = r.after
		}
		for name, raw := range map[string][]byte{
			"test-only-authority-card.cbor":   r.card,
			"test-only-expected-state.cbor":   checkpointWire(t, want),
			"test-only-expected-pending.cbor": pending,
		} {
			if err := os.WriteFile(filepath.Join(dir, name), raw, 0o600); err != nil {
				t.Fatal(err)
			}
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
	for _, mode := range []string{"before", "after"} {
		dir := t.TempDir()
		cmd := exec.Command(os.Args[0], "-test.run=^TestSignedCheckpointIssuanceActualProcessInterruption$", "-test.count=1")
		cmd.Env = append(os.Environ(), signedIssuanceCrashMode+"="+mode, signedIssuanceCrashDir+"="+dir)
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
		want, e := os.ReadFile(filepath.Join(dir, "test-only-expected-state.cbor"))
		if e != nil {
			t.Fatal(e)
		}
		pending, e := os.ReadFile(filepath.Join(dir, "test-only-expected-pending.cbor"))
		if e != nil {
			t.Fatal(e)
		}
		s := openSignedTestStore(t, dir)
		got, e := s.Read(t.Context(), card, nil)
		if e != nil {
			t.Fatal(mode, e)
		}
		p, e := got.State()
		if e != nil || p.Value.Sequence != seq || p.LocalGeneration != gen || !bytes.Equal(checkpointWire(t, got), want) {
			t.Fatal(mode, p, e)
		}
		checkSignedPending(t, s, pending)
	}
}
