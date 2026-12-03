package cli

import "testing"

func TestMemberTargetMatchesFingerprintAsTyped(t *testing.T) {
	t.Parallel()
	target := memberTarget{deviceID: "0123abcd", fingerprint: "abcd-ef01-2345-6789-abcd-ef01-2345-6789"}
	for _, typed := range []string{
		"0123abcd",
		"abcd-ef01-2345-6789-abcd-ef01-2345-6789",
		"ABCD-EF01-2345-6789-ABCD-EF01-2345-6789",
		"abcdef0123456789abcdef0123456789",
		" abcd ef01 2345 6789 abcd ef01 2345 6789 ",
	} {
		if !target.matches(typed) {
			t.Errorf("%q does not match", typed)
		}
	}
	for _, typed := range []string{"abcd-ef01", "xyz", "-", "0123abcd0"} {
		if target.matches(typed) {
			t.Errorf("%q matches", typed)
		}
	}
}
