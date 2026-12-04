package process

import "golang.org/x/sys/unix"

// Harden keeps debuggers out of enbu's memory, which holds decrypted secrets
// and, with the keyring backend, the private key: after PT_DENY_ATTACH the
// kernel refuses ptrace attaches to this process, as it would to a program
// the hardened runtime protects (release builds are not signed with it).
// The flag does not pass to a command enbu run starts. Root, or a process
// holding the task port, can still read memory; this stops the ordinary
// same-user debugger.
func Harden() error {
	return unix.PtraceDenyAttach()
}
