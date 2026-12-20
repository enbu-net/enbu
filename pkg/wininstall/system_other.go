//go:build !windows

package wininstall

// Locate finds this user's installation; elsewhere than Windows there is
// none.
func Locate() (Layout, error) {
	return Layout{}, ErrUnsupported
}
