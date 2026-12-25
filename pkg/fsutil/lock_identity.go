package fsutil

import "os"

// MatchesRegularFile checks that the rooted directory entry still
// names the exact regular file whose OS lock this handle owns. It
// does not authorize a hostile local actor to replace/unlink the lock
// after the check; callers must keep their dedicated state directory
// private, as with the existing LockFile contract.
func (l *Lock) MatchesRegularFile(root *os.Root, name string) (bool, error) {
	if l == nil || l.f == nil || root == nil {
		return false, os.ErrInvalid
	}
	actual, err := l.f.Stat()
	if err != nil {
		return false, err
	}
	entry, err := root.Lstat(name)
	if err != nil {
		return false, err
	}
	return actual.Mode().IsRegular() && entry.Mode().IsRegular() && os.SameFile(actual, entry), nil
}
