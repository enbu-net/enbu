package process

import (
	"fmt"

	"golang.org/x/sys/windows"
)

// limitedAccess is what other processes of this user keep: they may query
// enbu (as os.FindProcess does), wait for it and end it, but not read or
// write its memory, open its threads or inject code.
const limitedAccess = windows.PROCESS_QUERY_LIMITED_INFORMATION | windows.PROCESS_QUERY_INFORMATION |
	windows.SYNCHRONIZE | windows.READ_CONTROL | windows.PROCESS_TERMINATE

// Harden keeps other processes of the same user out of enbu's memory, which
// holds decrypted secrets and, with the keyring backend, the private key. It
// replaces the process DACL, which by default grants this user full access,
// with one that grants SYSTEM full access and this user, and the owner, only
// limitedAccess. The OWNER RIGHTS entry takes away the owner's implicit right
// to rewrite the DACL, so a same-user process would need a privilege to undo
// it. Processes enbu starts get the default DACL again.
func Harden() error {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return fmt.Errorf("reading the process user: %w", err)
	}
	access := fmt.Sprintf("0x%x", limitedAccess)
	sd, err := windows.SecurityDescriptorFromString("D:P(A;;GA;;;SY)(A;;" + access + ";;;OW)(A;;" + access + ";;;" + user.User.Sid.String() + ")")
	if err != nil {
		return fmt.Errorf("building the process DACL: %w", err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return fmt.Errorf("building the process DACL: %w", err)
	}
	info := windows.SECURITY_INFORMATION(windows.DACL_SECURITY_INFORMATION | windows.PROTECTED_DACL_SECURITY_INFORMATION)
	if err := windows.SetSecurityInfo(windows.CurrentProcess(), windows.SE_KERNEL_OBJECT, info, nil, nil, dacl, nil); err != nil {
		return fmt.Errorf("setting the process DACL: %w", err)
	}
	return nil
}
