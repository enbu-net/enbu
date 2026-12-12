package cli

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"runtime"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

const jobHelperFinished = 23

// TestRunJobHelperProcess is the child of TestKillOnCloseJobEndsProcesses: it
// waits long enough that only the job can end it in time.
func TestRunJobHelperProcess(t *testing.T) {
	t.Parallel()
	if os.Getenv("ENBU_TEST_JOB_HELPER") != "1" {
		return
	}
	if _, err := os.Stdout.WriteString("waiting\n"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(30 * time.Second)
	os.Exit(jobHelperFinished)
}

func TestKillOnCloseJobEndsProcesses(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	child := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestRunJobHelperProcess$")
	child.Env = append(os.Environ(), "ENBU_TEST_JOB_HELPER=1")
	stdout, err := child.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if child.ProcessState == nil {
			_ = child.Process.Kill()
			_ = child.Wait()
		}
	}()
	job, err := newKillOnCloseJob()
	if err != nil {
		t.Fatal(err)
	}
	access := uint32(windows.PROCESS_SET_QUOTA | windows.PROCESS_TERMINATE | windows.SYNCHRONIZE)
	process, err := windows.OpenProcess(access, false, uint32(child.Process.Pid))
	if err != nil {
		_ = windows.CloseHandle(job)
		t.Fatal(err)
	}
	defer func() { _ = windows.CloseHandle(process) }()
	if err := windows.AssignProcessToJobObject(job, process); err != nil {
		_ = windows.CloseHandle(job)
		t.Fatal(err)
	}
	if line, err := bufio.NewReader(stdout).ReadString('\n'); err != nil || line != "waiting\n" {
		_ = windows.CloseHandle(job)
		t.Fatalf("waiting for child: %q, %v", line, err)
	}
	if state, err := windows.WaitForSingleObject(process, 0); err != nil || state != uint32(windows.WAIT_TIMEOUT) {
		_ = windows.CloseHandle(job)
		t.Fatalf("child was not running before closing the job: %d, %v", state, err)
	}
	// Closing the last handle stands in for enbu ending.
	if err := windows.CloseHandle(job); err != nil {
		t.Fatal(err)
	}
	if state, err := windows.WaitForSingleObject(process, 10000); err != nil || state != windows.WAIT_OBJECT_0 {
		t.Fatalf("the process outlived the job: %d, %v", state, err)
	}
	// Windows can report exit code zero on job termination. The helper's
	// own completion has a distinct code and cannot count as termination.
	if err := child.Wait(); err != nil && child.ProcessState == nil {
		t.Fatal(err)
	}
	if child.ProcessState.ExitCode() == jobHelperFinished {
		t.Fatal("the helper ran to completion")
	}
}

func TestMergedEnvFoldsCaseOnWindows(t *testing.T) {
	t.Parallel()
	got := mergedEnv([]string{"Path=C:\\Windows"}, map[string]string{"PATH": "C:\\tools"}, false)
	if len(got) != 1 || got[0] != "PATH=C:\\tools" {
		t.Fatalf("mergedEnv = %q, want one PATH", got)
	}
}

func TestKillOnCloseJobLimits(t *testing.T) {
	t.Parallel()
	job, err := newKillOnCloseJob()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = windows.CloseHandle(job) }()

	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	var pin runtime.Pinner
	defer pin.Unpin()
	addr, size, err := pinJobLimits(&pin, &limits)
	if err != nil {
		t.Fatal(err)
	}
	var read uint32
	if err := windows.QueryInformationJobObject(job, windows.JobObjectExtendedLimitInformation, addr, size, &read); err != nil {
		t.Fatal(err)
	}
	if read != size {
		t.Fatalf("Windows returned %d bytes for a %d-byte limit structure", read, size)
	}
	const want = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE | windows.JOB_OBJECT_LIMIT_BREAKAWAY_OK
	if got := limits.BasicLimitInformation.LimitFlags; got != want {
		t.Fatalf("job limits = %#x, want %#x", got, want)
	}
}
