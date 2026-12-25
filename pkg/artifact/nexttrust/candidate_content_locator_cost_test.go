package nexttrust_test

import (
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func checkDenseProposedContentLocators(t *testing.T, f candidateBuilt) {
	t.Helper()
	legacyBytes, dualBytes, minExtra, maxExtra := 0, 0, 0, 0
	objects := f.bundles[2].Objects[1:]
	for i, raw := range objects {
		ref, err := nextwire.MakeCandidateContentLocator(raw, limit)
		if err != nil {
			t.Fatal(err)
		}
		original, err := artifact.EncodeBounded(ref.Object, limit)
		if err != nil {
			t.Fatal(err)
		}
		candidate, err := nextwire.EncodeCandidateContentLocator(&ref, limit)
		if err != nil {
			t.Fatal(err)
		}
		extra := len(candidate) - len(original)
		if i == 0 {
			minExtra = extra
		}
		minExtra, maxExtra = min(minExtra, extra), max(maxExtra, extra)
		legacyBytes += len(original)
		dualBytes += len(candidate)
	}
	t.Logf("actual dense1000 initial control distinct objects once (excluding signed Anchor): %d refs, legacy SHA384 byte-string %d bytes, proposed dual tuple %d bytes (+%d; %d–%d/reference). This is object-inventory encoding cost, not actual new wire/multi-device estimate.", len(objects), legacyBytes, dualBytes, dualBytes-legacyBytes, minExtra, maxExtra)
}
