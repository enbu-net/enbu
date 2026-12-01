package wsp

import (
	"errors"
	"fmt"
	"unicode"
	"unicode/utf8"
)

// MaxDeviceNameBytes bounds a device name in a join request or Control.
const MaxDeviceNameBytes = 64

// ValidateDeviceName accepts "" or a short single line of visible text. A name
// is display only, chosen by the device that asks to join, so it must not be
// able to break a line or reorder the text around it (Unicode control and
// format characters, bidi overrides included).
func ValidateDeviceName(name string) error {
	if name == "" {
		return nil
	}
	if len(name) > MaxDeviceNameBytes {
		return fmt.Errorf("device name is longer than %d bytes", MaxDeviceNameBytes)
	}
	if !utf8.ValidString(name) {
		return errors.New("device name is not UTF-8")
	}
	for _, r := range name {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) {
			return fmt.Errorf("device name contains the control character %U", r)
		}
	}
	if name[0] == ' ' || name[len(name)-1] == ' ' {
		return errors.New("device name starts or ends with a space")
	}
	return nil
}
