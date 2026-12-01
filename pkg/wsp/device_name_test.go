package wsp

import (
	"strings"
	"testing"
)

func TestValidateDeviceName(t *testing.T) {
	t.Parallel()
	for _, ok := range []string{"", "kota@MacBook-Pro", "こたの MacBook", "Bob's laptop 2"} {
		if err := ValidateDeviceName(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"a\nb", "a\tb", "\u202eevil", "a\u200bb", "a\u2028b", " lead", "trail ", "\xff", strings.Repeat("x", MaxDeviceNameBytes+1)} {
		if err := ValidateDeviceName(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}
