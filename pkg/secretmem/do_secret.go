//go:build goexperiment.runtimesecret

package secretmem

import (
	"runtime"
	"runtime/secret"
)

// Do calls f and erases its temporaries on platforms supported by Go.
func Do(f func()) { secret.Do(f) }

// inDo reports whether the caller runs inside Do.
func inDo() bool { return secret.Enabled() }

// The experiment also builds on platforms where secret.Do just calls f.
const erasing = runtime.GOOS == "linux" && (runtime.GOARCH == "amd64" || runtime.GOARCH == "arm64")
