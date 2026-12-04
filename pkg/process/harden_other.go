//go:build !linux && !darwin && !windows

package process

// Harden has nothing to set on this platform.
func Harden() error { return nil }
