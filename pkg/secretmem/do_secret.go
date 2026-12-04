//go:build goexperiment.runtimesecret

package secretmem

import "runtime/secret"

// Do calls f and erases the temporaries it leaves.
func Do(f func()) { secret.Do(f) }

// inDo reports whether the caller runs inside Do.
func inDo() bool { return secret.Enabled() }

const erasing = true
