package process

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// TestHardenHelperProcess hardens itself when ENBU_TEST_HARDEN_HELPER is set,
// then starts a command, as enbu run does.
func TestHardenHelperProcess(t *testing.T) {
	t.Parallel()
	if os.Getenv("ENBU_TEST_HARDEN_HELPER") != "harden" {
		return
	}
	if err := Harden(); err != nil {
		_, _ = os.Stdout.WriteString(err.Error())
		os.Exit(2)
	}
	out, err := exec.Command("/bin/echo", "started").Output()
	if err != nil {
		os.Exit(3)
	}
	_, _ = os.Stdout.Write(out)
	os.Exit(0)
}

// Harden succeeds in a process no debugger holds, and that process can still
// start commands.
func TestHardenKeepsStartingCommands(t *testing.T) {
	t.Parallel()
	cmd := exec.Command(os.Args[0], "-test.run=^TestHardenHelperProcess$")
	cmd.Env = append(os.Environ(), "ENBU_TEST_HARDEN_HELPER=harden")
	out, err := cmd.Output()
	if err != nil || strings.TrimSpace(string(out)) != "started" {
		t.Fatalf("helper: %v %q", err, out)
	}
}
