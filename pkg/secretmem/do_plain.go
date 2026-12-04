//go:build !goexperiment.runtimesecret

package secretmem

// Do calls f. This build has no runtime/secret to erase what f leaves.
func Do(f func()) { f() }

func inDo() bool { return false }

const erasing = false
