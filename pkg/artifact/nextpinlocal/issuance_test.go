package nextpinlocal

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
)

func TestCandidateIssuanceExactRetryAndConflict(t *testing.T) {
	t.Parallel()
	f := actualIssuanceFixture(t)
	p := f.verified(t, f.authored(t))
	q := f.verified(t, f.authored(t))
	dir := t.TempDir()
	s := openTestPin(t, dir)
	ctx := t.Context()
	mustCommitPin(t, s, f.genesis, 0)
	if _, err := s.StageIssuance(ctx, p, 0); !errors.Is(err, nexttrust.ErrCandidatePinGeneration) {
		t.Fatal(err)
	}
	if _, err := s.StageIssuance(ctx, &nexttrust.VerifiedCandidateIssuance{}, 1); !errors.Is(err, artifact.ErrInvalid) {
		t.Fatal(err)
	}
	pending, err := s.StageIssuance(ctx, p, 1)
	if err != nil {
		t.Fatal(err)
	}
	raw := pending.Wire()
	if again, err := s.StageIssuance(ctx, p, 1); err != nil || !bytes.Equal(again.Wire(), raw) {
		t.Fatal(err)
	}
	if _, err := s.StageIssuance(ctx, q, 1); !errors.Is(err, nexttrust.ErrCandidateIssuanceConflict) {
		t.Fatal(err)
	}
	// Fresh process-equivalent store and actual checked replay of pending bytes.
	s2 := openTestPin(t, dir)
	recovered, err := s2.ReadIssuance(ctx)
	if err != nil || !bytes.Equal(recovered.Wire(), raw) {
		t.Fatal(err)
	}
	v, err := nexttrust.VerifyRecoveredCandidateIssuance(ctx, f.source, &f.input, recovered, f.genesis, f.budget)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := v.Plan()
	if err != nil {
		t.Fatal(err)
	}
	r := f.receipt(t, plan)
	fork, err := q.Plan()
	if err != nil {
		t.Fatal(err)
	}
	bad := f.receipt(t, fork)
	if _, err := s2.CompleteIssuance(ctx, bad, 1); !errors.Is(err, nexttrust.ErrCandidateIssuanceConflict) {
		t.Fatal(err)
	}
	if _, err := s2.Commit(ctx, r, 1); !errors.Is(err, ErrCandidateIssuancePending) {
		t.Fatal(err)
	}
	injected := errors.New("interrupted after pin before outbox remove")
	if _, err := s2.completeIssuance(ctx, r, 1, func() error { return injected }); !errors.Is(err, injected) {
		t.Fatal(err)
	}
	if got, err := s2.Read(ctx); err != nil || got.LocalGeneration != 2 || got.Value.Anchor != plan.Cut.Anchor.Owner {
		t.Fatal(got, err)
	}
	if got, err := s2.ReadIssuance(ctx); err != nil || !bytes.Equal(got.Wire(), raw) {
		t.Fatal(err)
	}
	if _, err := s2.CompleteIssuance(ctx, r, 1); !errors.Is(err, nexttrust.ErrCandidatePinGeneration) {
		t.Fatal(err)
	}
	if got, err := s2.CompleteIssuance(ctx, r, 2); err != nil || got.LocalGeneration != 2 {
		t.Fatal(got, err)
	}
	if _, err := s2.ReadIssuance(ctx); !errors.Is(err, ErrNoCandidateIssuance) {
		t.Fatal(err)
	}
	if got, err := s2.CompleteIssuance(ctx, r, 2); err != nil || got.LocalGeneration != 2 {
		t.Fatal(got, err)
	}
	if _, err := s2.StageIssuance(ctx, q, 2); !errors.Is(err, nexttrust.ErrCandidatePinLink) {
		t.Fatal(err)
	}
}

func TestCandidateIssuanceLocalCorruptionRefusesOverwrite(t *testing.T) {
	t.Parallel()
	f := actualIssuanceFixture(t)
	p := f.verified(t, f.authored(t))
	dir := t.TempDir()
	s := openTestPin(t, dir)
	mustCommitPin(t, s, f.genesis, 0)
	raw := []byte("corrupt synthetic local state")
	name := filepath.Join(dir, issuanceName)
	if err := os.WriteFile(name, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.StageIssuance(t.Context(), p, 1); err == nil {
		t.Fatal("overwrote corrupt pending")
	}
	if got, err := os.ReadFile(name); err != nil || !bytes.Equal(got, raw) {
		t.Fatal(err)
	}
}

const issuanceCrashMode = "ENBU_NEXT_ISSUANCE_CRASH"
const issuanceCrashDir = "ENBU_NEXT_ISSUANCE_CRASH_DIR"

// Real child-process death at each local atomic transition. Network
// publication recovery is tested separately against the local HTTP registry.
func TestCandidateIssuanceProcessInterruption(t *testing.T) {
	t.Parallel()
	if mode := os.Getenv(issuanceCrashMode); mode != "" {
		f := actualIssuanceFixture(t)
		p := f.verified(t, f.authored(t))
		s := openTestPin(t, os.Getenv(issuanceCrashDir))
		mustCommitPin(t, s, f.genesis, 0)
		if mode == "before-stage" {
			_, err := s.stageIssuance(t.Context(), p, 1, func() error { os.Exit(75); return nil })
			t.Fatal(err)
		}
		if _, err := s.StageIssuance(t.Context(), p, 1); err != nil {
			t.Fatal(err)
		}
		if mode == "after-stage" {
			os.Exit(76)
		}
		plan, err := p.Plan()
		if err != nil {
			t.Fatal(err)
		}
		r := f.receipt(t, plan)
		if mode == "after-pin" {
			_, err := s.completeIssuance(t.Context(), r, 1, func() error { os.Exit(77); return nil })
			t.Fatal(err)
		}
		t.Fatal("bad child mode")
	}
	for i, mode := range []string{"before-stage", "after-stage", "after-pin"} {
		dir := t.TempDir()
		cmd := exec.Command(os.Args[0], "-test.run=^TestCandidateIssuanceProcessInterruption$", "-test.count=1")
		cmd.Env = append(os.Environ(), issuanceCrashMode+"="+mode, issuanceCrashDir+"="+dir)
		out, err := cmd.CombinedOutput()
		var exited *exec.ExitError
		if !errors.As(err, &exited) || exited.ExitCode() != 75+i {
			t.Fatal(mode, err, string(out))
		}
		s := openTestPin(t, dir)
		pin, err := s.Read(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		pending, err := s.ReadIssuance(t.Context())
		if i == 0 {
			if !errors.Is(err, ErrNoCandidateIssuance) || pin.LocalGeneration != 1 {
				t.Fatal(pin, err)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		prior, next := pending.Positions()
		if i == 1 && (pin.LocalGeneration != 1 || pin.Value != prior) || i == 2 && (pin.LocalGeneration != 2 || pin.Value != next) {
			t.Fatal(pin, err)
		}
	}
}

func TestCandidateIssuanceRejectsUnverifiedInventory(t *testing.T) {
	t.Parallel()
	f := actualIssuanceFixture(t)
	ctx := t.Context()
	plan := f.authored(t)
	p := f.verified(t, plan)
	raw, err := p.Wire()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := nexttrust.DecodeCandidateIssuance(raw, len(raw)-1); err == nil {
		t.Fatal("accepted over budget")
	}
	raw[len(raw)-1] ^= 1
	if _, err := nexttrust.DecodeCandidateIssuance(raw, 4<<20); err == nil {
		t.Fatal("accepted damaged bytes")
	}
	fresh, err := p.Wire()
	if err != nil || bytes.Equal(raw, fresh) {
		t.Fatal(err)
	}
	// The extra bytes are a synthetic encrypted-format-independent
	// placeholder, intentionally NOT part of any signed object graph.
	plan.Bundles[1].Objects = append(plan.Bundles[1].Objects, []byte("unreferenced synthetic bytes"))
	_, locs, err := nexttrust.BuildCandidateFixtureReader(plan.Bundles, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 3, MaxObjects: 32, MaxBytes: 4 << 20})
	if err != nil {
		t.Fatal(err)
	}
	plan.Cut.Snapshot = locs[1]
	if got, err := nexttrust.PrepareCandidateIssuance(ctx, f.source, &f.input, plan, f.genesis, f.budget, 4<<20); got != nil || !errors.Is(err, nexttrust.ErrCandidateIssuanceInventory) {
		t.Fatal(got, err)
	}
}
