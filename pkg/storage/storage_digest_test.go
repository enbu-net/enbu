package storage

import (
	"testing"

	"github.com/opencontainers/go-digest"
	"pgregory.net/rapid"
)

// IsSHA256 accepts exactly the SHA-256 digests digest.Validate accepts.
func TestIsSHA256MatchesValidate(t *testing.T) {
	t.Parallel()
	valid := func(d digest.Digest) bool { return d.Validate() == nil && d.Algorithm() == digest.SHA384 }
	for _, d := range []digest.Digest{"", "sha256:", "sha256", digest.SHA384.FromString("x"), digest.Digest("sha256:" + string(make([]byte, 64))),
		digest.Digest("SHA256:" + digest.SHA384.FromString("x").Encoded()), digest.Digest("sha512:" + digest.SHA384.FromString("x").Encoded())} {
		if got, want := IsDigest(d), valid(d); got != want {
			t.Errorf("IsDigest(%q) = %v, want %v", d, got, want)
		}
	}
	rapid.Check(t, func(t *rapid.T) {
		d := digest.Digest(rapid.OneOf(
			rapid.String(),
			rapid.StringMatching(`sha256:[0-9a-fA-F]{63,65}`),
			rapid.StringMatching(`sha(256|384|512):[0-9a-f]{64}`),
		).Draw(t, "digest"))
		if got, want := IsDigest(d), valid(d); got != want {
			t.Fatalf("IsDigest(%q) = %v, want %v", d, got, want)
		}
	})
}
