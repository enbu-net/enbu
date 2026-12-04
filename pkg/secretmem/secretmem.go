// Package secretmem runs code that handles key material so that the
// temporaries it leaves are erased: registers and stack when it returns, heap
// once the garbage collector finds it unreachable. It uses runtime/secret
// when enbu is built with GOEXPERIMENT=runtimesecret, as task builds and
// releases are, on the platforms Go supports it (linux/amd64, linux/arm64);
// elsewhere Do only calls f.
package secretmem

// Run calls f through Do and returns what it returned.
func Run[T any](f func() (T, error)) (T, error) {
	var (
		out T
		err error
	)
	Do(func() { out, err = f() })
	return out, err
}
