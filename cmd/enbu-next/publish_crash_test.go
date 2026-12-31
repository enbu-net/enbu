package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"testing"
)

// Exit the actual writing process between the plaintext write and final
// verification. The callback never returns, so no Go defers can run.
func TestInterruptedSaveLeavesNoPlaintext(t *testing.T) {
	t.Parallel()
	testInterrupt(t, func(write func(io.Writer) error) error {
		return privateFile("finished.bin", write)
	})
}

func testInterrupt(t *testing.T, save func(func(io.Writer) error) error) {
	t.Helper()
	const child = "ENBU_TEST_INTERRUPT_SAVE"
	if os.Getenv(child) == "1" {
		err := save(func(w io.Writer) error {
			_, err := w.Write(bytes.Repeat([]byte("unverified bytes"), 16384))
			must(t, err)
			os.Exit(37)
			return nil
		})
		t.Fatal("save did not reach interrupt point", err)
	}
	dir := t.TempDir()
	self, err := os.Executable()
	must(t, err)
	cmd := exec.CommandContext(t.Context(), self, "-test.run=^"+t.Name()+"$")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), child+"=1")
	out, err := cmd.CombinedOutput()
	exit, ok := errors.AsType[*exec.ExitError](err)
	if !ok || exit.ExitCode() != 37 {
		t.Fatalf("child did not exit during write: %v, %s", err, out)
	}
	entries, err := os.ReadDir(dir)
	must(t, err)
	if len(entries) != 0 {
		t.Fatalf("unexpected files after interrupt: %v", entries)
	}
}
