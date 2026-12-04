package process

import (
	"encoding/binary"
	"errors"
	"fmt"

	"golang.org/x/sys/windows"
)

// limitedAccess is what other processes of this user keep: they may query
// enbu (as os.FindProcess does), wait for it and end it, but not read or
// write its memory, open its threads or inject code.
const limitedAccess = windows.PROCESS_QUERY_LIMITED_INFORMATION | windows.PROCESS_QUERY_INFORMATION |
	windows.SYNCHRONIZE | windows.READ_CONTROL | windows.PROCESS_TERMINATE

// threadAccess is what they keep of its threads: no reading or setting a
// thread's registers, suspending it or impersonating through it.
const threadAccess = windows.THREAD_QUERY_LIMITED_INFORMATION | windows.SYNCHRONIZE | windows.READ_CONTROL

// Harden keeps other processes of the same user out of enbu's memory, which
// holds decrypted secrets and, with the keyring backend, the private key. It
// replaces the process DACL, which by default grants this user full access,
// with one that grants SYSTEM full access and this user, and the owner, only
// limitedAccess, and does the same with threadAccess for every thread the
// process has. The OWNER RIGHTS entry takes away the owner's implicit right
// to rewrite a DACL, so a same-user process would need a privilege to undo
// it.
//
// Windows gives each thread created later, as the Go runtime creates them,
// the token's default DACL, and changing that default would hand it to
// every program enbu starts as well, so those threads stay open to this
// user. Harden runs first thing in main, when the runtime has started most
// of the threads it keeps. Processes enbu starts get the default DACL.
func Harden() error {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return fmt.Errorf("reading the process user: %w", err)
	}
	sid := user.User.Sid.String()
	if err := protect(windows.CurrentProcess(), sid, limitedAccess); err != nil {
		return fmt.Errorf("setting the process DACL: %w", err)
	}
	if err := protectThreads(sid); err != nil {
		return fmt.Errorf("setting the thread DACLs: %w", err)
	}
	return nil
}

// protect replaces the DACL of h with one granting SYSTEM full access and
// the owner and the user sid only access.
func protect(h windows.Handle, sid string, access uint32) error {
	allowed := fmt.Sprintf("0x%x", access)
	sd, err := windows.SecurityDescriptorFromString("D:P(A;;GA;;;SY)(A;;" + allowed + ";;;OW)(A;;" + allowed + ";;;" + sid + ")")
	if err != nil {
		return err
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	info := windows.SECURITY_INFORMATION(windows.DACL_SECURITY_INFORMATION | windows.PROTECTED_DACL_SECURITY_INFORMATION)
	return windows.SetSecurityInfo(h, windows.SE_KERNEL_OBJECT, info, nil, nil, dacl, nil)
}

// protectThreads protects every thread this process has now.
func protectThreads(sid string) error {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPTHREAD, 0)
	if err != nil {
		return err
	}
	defer func() { _ = windows.CloseHandle(snapshot) }()
	pid := windows.GetCurrentProcessId()
	entry := windows.ThreadEntry32{Size: uint32(binary.Size(windows.ThreadEntry32{}))} //nolint:gosec // the struct is 28 bytes
	for err = windows.Thread32First(snapshot, &entry); err == nil; err = windows.Thread32Next(snapshot, &entry) {
		if entry.OwnerProcessID != pid {
			continue
		}
		if err := protectThread(entry.ThreadID, sid); err != nil {
			return err
		}
	}
	if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return nil
	}
	return err
}

func protectThread(id uint32, sid string) error {
	h, err := windows.OpenThread(windows.WRITE_DAC, false, id)
	if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
		return nil // the thread ended since the snapshot
	}
	if err != nil {
		return err
	}
	defer func() { _ = windows.CloseHandle(h) }()
	return protect(h, sid, threadAccess)
}
