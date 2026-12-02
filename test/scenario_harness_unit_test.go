//go:build scenario

package test

import (
	"fmt"
	"strings"
	"testing"
)

func TestCaptureStdoutHandlesOutputLargerThanPipeBuffer(t *testing.T) { //nolint:paralleltest // replaces os.Stdout
	want := strings.Repeat("x", 128*1024)

	got := captureStdout(t, func() {
		fmt.Print(want)
	})

	if got != want {
		t.Fatalf("captured output length = %d, want %d", len(got), len(want))
	}
}
