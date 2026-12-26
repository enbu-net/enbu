package nexttrust_test

import (
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func checkDenseProposedContentLocators(t *testing.T, f candidateBuilt) {
	t.Helper()
	digestBytes, descriptorBytes, minExtra, maxExtra := 0, 0, 0, 0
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
		digestBytes += len(original)
		descriptorBytes += len(candidate)
	}
	t.Logf("actual dense1000 control distinct objects (excluding signed Anchor): %d SHA256 refs %d bytes vs former SHA384 width %d bytes; local size descriptor tuples %d bytes (+%d; %d–%d/reference). This is object inventory encoding, not all wire/scale cost.", len(objects), digestBytes, len(objects)*50, descriptorBytes, descriptorBytes-digestBytes, minExtra, maxExtra)
}
