package process

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// opens reports which of memory reading and waiting another opener of this
// process gets.
func opens() string {
	pid := uint32(os.Getpid())
	result := func(access uint32) string {
		h, err := windows.OpenProcess(access, false, pid)
		if err != nil {
			return "denied"
		}
		_ = windows.CloseHandle(h)
		return "ok"
	}
	return "read=" + result(windows.PROCESS_VM_READ) + " wait=" + result(windows.SYNCHRONIZE)
}

// TestHardenHelperProcess hardens itself when ENBU_TEST_HARDEN_HELPER is set
// and reports what opening it by its ID gets.
func TestHardenHelperProcess(t *testing.T) {
	t.Parallel()
	if os.Getenv("ENBU_TEST_HARDEN_HELPER") != "harden" {
		return
	}
	before := opens()
	if err := Harden(); err != nil {
		_, _ = os.Stdout.WriteString(err.Error())
		os.Exit(2)
	}
	_, _ = os.Stdout.WriteString(before + " / " + opens())
	os.Exit(0)
}

// After Harden, opening enbu to read its memory is refused, while waiting
// for it still works.
func TestHardenRefusesMemoryReads(t *testing.T) {
	t.Parallel()
	cmd := exec.Command(os.Args[0], "-test.run=^TestHardenHelperProcess$")
	cmd.Env = append(os.Environ(), "ENBU_TEST_HARDEN_HELPER=harden")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("helper: %v %s", err, out)
	}
	const want = "read=ok wait=ok / read=denied wait=ok"
	if got := strings.TrimSpace(string(out)); got != want {
		t.Fatalf("opening the process before / after Harden = %q, want %q", got, want)
	}
}
