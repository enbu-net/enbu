package nextpinlocal

import (
	"errors"
	"os"
	"os/exec"
	"testing"
)

const crashMode = "ENBU_NEXT_CANDIDATE_PIN_TEST_CRASH"
const crashDir = "ENBU_NEXT_CANDIDATE_PIN_TEST_DIR"

// Actual child-process death, not power loss. The only file contents
// persisted are public pin data, not the child's synthetic key material.
func TestCandidatePinProcessInterruption(t *testing.T) {
	t.Parallel()
	if mode := os.Getenv(crashMode); mode != "" {
		dir := os.Getenv(crashDir)
		r := actualPinReceipts(t, false)
		s := openTestPin(t, dir)
		mustCommitPin(t, s, r.genesis, 0)
		if mode == "before" {
			_, err := s.commit(t.Context(), r.cut, 1, func() error { os.Exit(73); return nil })
			t.Fatal("expected actual process interruption", err)
		}
		if mode == "after" {
			mustCommitPin(t, s, r.cut, 1)
			os.Exit(74)
		}
		t.Fatal("unexpected child mode")
	}
	for _, mode := range []string{"before", "after"} {
		dir := t.TempDir()
		cmd := exec.Command(os.Args[0], "-test.run=^TestCandidatePinProcessInterruption$", "-test.count=1")
		cmd.Env = append(os.Environ(), crashMode+"="+mode, crashDir+"="+dir)
		out, err := cmd.CombinedOutput()
		var exited *exec.ExitError
		wantExit := 73
		wantSeq, wantGen := uint64(0), uint64(1)
		if mode == "after" {
			wantExit = 74
			wantSeq = 1
			wantGen = 2
		}
		if !errors.As(err, &exited) || exited.ExitCode() != wantExit {
			t.Fatal(mode, err, string(out))
		}
		// Fresh process died without releasing the explicit lock; the
		// operating system must release it, and the old or new exact
		// complete state is readable, never the temporary partial file.
		s := openTestPin(t, dir)
		p, err := s.Read(t.Context())
		if err != nil || p == nil || p.Value.Sequence != wantSeq || p.LocalGeneration != wantGen {
			t.Fatal(mode, p, err)
		}
	}
}
