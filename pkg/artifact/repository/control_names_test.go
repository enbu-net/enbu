package repository

import (
	"encoding/hex"
	"math/rand/v2"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
)

func TestControlNamesMatchHex(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(3, 17))
	for i := range 512 {
		var device artifact.Digest
		var scope artifact.ID
		for j := range device {
			// Include all 256 byte values and use high-entropy arbitrary bytes.
			device[j] = byte(i) ^ byte(r.Uint32N(256))
		}
		copy(scope[:], device[:])
		if got, want := deviceName(device), hex.EncodeToString(device[:]); got != want {
			t.Fatalf("device name: %q != %q", got, want)
		}
		if got, want := scopeName(scope), hex.EncodeToString(scope[:]); got != want {
			t.Fatalf("scope name: %q != %q", got, want)
		}
	}
}
