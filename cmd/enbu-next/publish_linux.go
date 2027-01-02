package main

import (
	"errors"
	"io"
	"os"
	"strconv"

	"golang.org/x/sys/unix"
)

func publishFile(root *os.Root, from, to string) error {
	d, err := root.Open(".")
	if err != nil {
		return err
	}
	defer func() { _ = d.Close() }()
	fd := int(d.Fd())
	err = unix.Renameat2(fd, from, fd, to, unix.RENAME_NOREPLACE)
	if errors.Is(err, unix.ENOSYS) || errors.Is(err, unix.EINVAL) || errors.Is(err, unix.EOPNOTSUPP) {
		return root.Link(from, to)
	}
	return err
}

// Linux keeps the inode anonymous until every byte has been verified and
// flushed. Even SIGKILL while writing leaves no directory entry.
func publishVerified(root *os.Root, to string, write func(io.Writer) error) error {
	d, err := root.Open(".")
	if err != nil {
		return err
	}
	defer func() { _ = d.Close() }()
	dir := int(d.Fd())
	fd, err := unix.Openat(dir, ".", unix.O_TMPFILE|unix.O_RDWR|unix.O_CLOEXEC, 0o600)
	if err != nil {
		if unsupportedTmp(err) || errors.Is(err, unix.EISDIR) {
			return publishNamed(root, to, write)
		}
		return err
	}
	f := os.NewFile(uintptr(fd), "enbu")
	defer func() { _ = f.Close() }()
	if err := writeAndSync(f, write); err != nil {
		return err
	}
	err = unix.Linkat(fd, "", dir, to, unix.AT_EMPTY_PATH)
	if !unsupportedTmp(err) {
		return err
	}
	// Older kernels require the procfs spelling for unprivileged users.
	err = unix.Linkat(unix.AT_FDCWD, "/proc/self/fd/"+strconv.Itoa(fd), dir, to, unix.AT_SYMLINK_FOLLOW)
	if !unsupportedTmp(err) {
		return err
	}
	// A sandbox can allow anonymous files but deny both link methods.
	// Copy only verified bytes; the source callback is never replayed.
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	return publishCopy(root, to, f)
}

func unsupportedTmp(err error) bool {
	return errors.Is(err, unix.ENOSYS) || errors.Is(err, unix.EOPNOTSUPP) ||
		errors.Is(err, unix.ENOENT) || errors.Is(err, unix.EINVAL) ||
		errors.Is(err, unix.EPERM) || errors.Is(err, unix.EACCES)
}
