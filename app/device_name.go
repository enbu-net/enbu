package app

import (
	"os"
	"os/user"
	"strings"
	"unicode/utf8"

	"github.com/enbu-net/enbu/pkg/wsp"
)

// DefaultDeviceName is the name a device asks to join under when the person
// gives none: the OS user and the computer, as in "kota@MacBook-Pro". It only
// helps an admin recognize the request; the fingerprint identifies the device.
func DefaultDeviceName() string {
	who := ""
	if u, err := user.Current(); err == nil {
		who = u.Username
		// Windows reports DOMAIN\user.
		if i := strings.LastIndexByte(who, '\\'); i >= 0 {
			who = who[i+1:]
		}
	}
	host, _ := os.Hostname()
	// macOS adds .local, and some hosts report a fully qualified name.
	host, _, _ = strings.Cut(host, ".")
	return deviceName(who, host)
}

func deviceName(who, host string) string {
	who, host = cleanName(who), cleanName(host)
	name := who
	switch {
	case who != "" && host != "":
		name = who + "@" + host
	case host != "":
		name = host
	}
	for len(name) > wsp.MaxDeviceNameBytes {
		_, size := utf8.DecodeLastRuneInString(name)
		name = name[:len(name)-size]
	}
	name = strings.TrimSpace(name)
	if wsp.ValidateDeviceName(name) != nil {
		return ""
	}
	return name
}

// cleanName drops what ValidateDeviceName refuses from a system-supplied name.
func cleanName(s string) string {
	s = strings.ToValidUTF8(s, "")
	var b strings.Builder
	for _, r := range s {
		if wsp.ValidateDeviceName(string(r)) == nil {
			b.WriteRune(r)
		}
	}
	return strings.TrimSpace(b.String())
}
