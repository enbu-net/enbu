package cli

import (
	"fmt"
	"math"
	"reflect"
	"runtime"
	"sync"

	"golang.org/x/sys/windows"
)

// containCommand puts enbu into a job object that ends every process in it
// once its last handle closes. The command and the processes it starts inherit
// the job, and enbu holds the only handle, so the processes that hold the
// secrets end with enbu however it ends: Ctrl-C, a closed console, or
// TerminateProcess from Task Manager or a parent such as an editor. Windows
// cannot forward a termination signal, so without the job a killed enbu would
// leave the command running on its own.
func containCommand() error { return joinKillOnCloseJob() }

// joinKillOnCloseJob runs once per process: enbu needs one job however many
// commands it runs, as in tests.
var joinKillOnCloseJob = sync.OnceValue(func() error {
	job, err := newKillOnCloseJob()
	if err != nil {
		return err
	}
	if err := windows.AssignProcessToJobObject(job, windows.CurrentProcess()); err != nil {
		_ = windows.CloseHandle(job)
		return fmt.Errorf("joining the job object: %w", err)
	}
	// The handle stays open on purpose: the job lives exactly as long as enbu.
	return nil
})

// newKillOnCloseJob creates a job that terminates its processes when its last
// handle closes. A process may still leave the job if it asks to when it
// starts a child (CREATE_BREAKAWAY_FROM_JOB), which only programs that mean to
// outlive their parent do; refusing would make them fail to start.
func newKillOnCloseJob() (windows.Handle, error) {
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{
		BasicLimitInformation: windows.JOBOBJECT_BASIC_LIMIT_INFORMATION{
			LimitFlags: windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE | windows.JOB_OBJECT_LIMIT_BREAKAWAY_OK,
		},
	}
	var pin runtime.Pinner
	defer pin.Unpin()
	addr, size, err := pinJobLimits(&pin, &info)
	if err != nil {
		return 0, err
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0, fmt.Errorf("creating a job object: %w", err)
	}
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, addr, size); err != nil {
		_ = windows.CloseHandle(job)
		return 0, fmt.Errorf("configuring the job object: %w", err)
	}
	return job, nil
}

// The Windows bindings take an integer address, which does not keep the
// Go object alive. Pin the structure until the caller completes the syscall.
func pinJobLimits(pin *runtime.Pinner, info *windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION) (uintptr, uint32, error) {
	v := reflect.ValueOf(info)
	size := v.Type().Elem().Size()
	if size > math.MaxUint32 {
		return 0, 0, windows.ERROR_BAD_LENGTH
	}
	pin.Pin(info)
	return v.Pointer(), uint32(size), nil
}
