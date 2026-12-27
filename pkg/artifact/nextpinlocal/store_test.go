package nextpinlocal

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
)

func openTestPin(t *testing.T, dir string) *Store {
	t.Helper()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}
func mustCommitPin(t *testing.T, s *Store, r *nexttrust.CandidatePinReceipt, expected uint64) *nexttrust.CandidatePinState {
	t.Helper()
	p, err := s.Commit(t.Context(), r, expected)
	if err != nil || p == nil {
		t.Fatal(p, err)
	}
	return p
}
func TestCandidatePinGenerationRollbackForkAndIdentity(t *testing.T) {
	t.Parallel()
	r := actualPinReceipts(t, true)
	dir := t.TempDir()
	s := openTestPin(t, dir)
	if p, err := s.Read(t.Context()); p != nil || !errors.Is(err, ErrNoCandidatePin) {
		t.Fatal(p, err)
	}
	if p, err := s.Commit(t.Context(), &nexttrust.CandidatePinReceipt{}, 0); p != nil || !errors.Is(err, artifact.ErrInvalid) {
		t.Fatal(p, err)
	}
	if p, err := s.Commit(t.Context(), r.cut, 0); p != nil || !errors.Is(err, nexttrust.ErrCandidatePinLink) {
		t.Fatal(p, err)
	}
	gen := mustCommitPin(t, s, r.genesis, 0)
	if gen.LocalGeneration != 1 || gen.Value.Sequence != 0 {
		t.Fatal(gen)
	}
	if same := mustCommitPin(t, s, r.genesis, 1); *same != *gen {
		t.Fatal("idempotent genesis changed")
	}
	if p, err := s.Commit(t.Context(), r.cut, 0); p != nil || !errors.Is(err, nexttrust.ErrCandidatePinGeneration) {
		t.Fatal(p, err)
	}
	cut := mustCommitPin(t, s, r.cut, 1)
	if cut.LocalGeneration != 2 || cut.Value.Sequence != 1 {
		t.Fatal(cut)
	}
	for _, v := range []struct {
		receipt *nexttrust.CandidatePinReceipt
		want    error
	}{
		{r.genesis, nexttrust.ErrCandidatePinRollback},
		{r.fork, nexttrust.ErrCandidatePinFork},
		{actualPinReceipts(t, false).genesis, nexttrust.ErrCandidatePinIdentity},
	} {
		if p, err := s.Commit(t.Context(), v.receipt, 2); p != nil || !errors.Is(err, v.want) {
			t.Fatal(p, err, v.want)
		}
	}
	if same := mustCommitPin(t, s, r.cut, 2); *same != *cut {
		t.Fatal("idempotent cut changed")
	}
	fresh := openTestPin(t, dir)
	p, err := fresh.Read(t.Context())
	if err != nil || p == nil || *p != *cut {
		t.Fatal(p, err)
	}
	p.LocalGeneration = 1000 // caller changes cannot mutate durable state
	actual, err := fresh.Read(t.Context())
	if err != nil || actual == nil || *actual != *cut {
		t.Fatal(actual, err)
	}
}
func TestCandidatePinConcurrentCompareGeneration(t *testing.T) {
	t.Parallel()
	r := actualPinReceipts(t, false)
	dir := t.TempDir()
	a, b := openTestPin(t, dir), openTestPin(t, dir)
	mustCommitPin(t, a, r.genesis, 0)
	errs := make(chan error, 2)
	var wg sync.WaitGroup
	for _, s := range []*Store{a, b} {
		wg.Go(func() { _, err := s.Commit(t.Context(), r.cut, 1); errs <- err })
	}
	wg.Wait()
	close(errs)
	success, stale := 0, 0
	for err := range errs {
		if err == nil {
			success++
		} else if errors.Is(err, nexttrust.ErrCandidatePinGeneration) {
			stale++
		} else {
			t.Fatal(err)
		}
	}
	if success != 1 || stale != 1 {
		t.Fatal(success, stale)
	}
	p, err := a.Read(t.Context())
	if err != nil || p == nil || p.LocalGeneration != 2 || p.Value.Sequence != 1 {
		t.Fatal(p, err)
	}
}
func TestCandidatePinBeforeRenameFailureAndCorruptState(t *testing.T) {
	t.Parallel()
	r := actualPinReceipts(t, false)
	dir := t.TempDir()
	s := openTestPin(t, dir)
	gen := mustCommitPin(t, s, r.genesis, 0)
	interrupt := errors.New("synthetic interruption before rename")
	if p, err := s.commit(t.Context(), r.cut, 1, func() error { return interrupt }); p != nil || !errors.Is(err, interrupt) {
		t.Fatal(p, err)
	}
	p, err := s.Read(t.Context())
	if err != nil || p == nil || *p != *gen {
		t.Fatal(p, err)
	}
	if err := os.WriteFile(filepath.Join(dir, pinName), []byte{0xff}, 0o600); err != nil {
		t.Fatal(err)
	}
	if p, err := s.Read(t.Context()); p != nil || err == nil {
		t.Fatal("corrupt state accepted")
	}
	if p, err := s.Commit(t.Context(), r.cut, 1); p != nil || err == nil {
		t.Fatal("corrupt state overwritten")
	}
}
