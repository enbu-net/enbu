package storage

import (
	"fmt"
	"strings"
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

func TestRevFromNameMatchesDigestValidation(t *testing.T) {
	t.Parallel()
	prefix, err := NamePrefix(ArtifactControl)
	if err != nil {
		t.Fatal(err)
	}
	h := []byte(SumString("revision").Encoded())
	for i, old := range h {
		for c := range 256 {
			h[i] = byte(c)
			encoded := string(h)
			want := digest.NewDigestFromEncoded(Algorithm, encoded)
			got, ok := RevFromName(prefix, prefix+encoded)
			wantOK := want.Validate() == nil
			if ok != wantOK || ok && got != want {
				t.Fatalf("position %d byte %d: %q %v", i, c, got, ok)
			}
		}
		h[i] = old
	}
	for _, name := range []string{"", prefix, prefix + "a", prefix + strings.Repeat("a", 95), prefix + strings.Repeat("a", 97), "wrong-" + string(h)} {
		if _, ok := RevFromName(prefix, name); ok {
			t.Fatalf("accepted %q", name)
		}
	}
}

func BenchmarkRevFromName(b *testing.B) {
	prefix, err := NamePrefix(ArtifactControl)
	if err != nil {
		b.Fatal(err)
	}
	names := make([]string, 10000)
	for i := range names {
		names[i] = prefix + SumString(fmt.Sprint(i)).Encoded()
		if i%4 == 1 {
			names[i] = "foreign-" + names[i]
		}
		if i%4 == 2 {
			names[i] = prefix + strings.Repeat("g", 96)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		count := 0
		for _, name := range names {
			if d, ok := RevFromName(prefix, name); ok && len(d) > 0 {
				count++
			}
		}
		if count != 5000 {
			b.Fatal(count)
		}
	}
}
