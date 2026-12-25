package artifact

import (
	"encoding/hex"
	"slices"
	"testing"
)

func TestProofShapeMatchesCanonicalReceiptEncoding(t *testing.T) {
	t.Parallel()
	var r Register
	if err := r.ApplyVerified(Digest{1}, changes(edit(1, nil))); err != nil {
		t.Fatal(err)
	}
	c := changes(edit(1, nil, 1), edit(2, nil))
	c.Origins = []Digest{{9}, {10}}
	if err := r.ApplyVerified(Digest{2}, c); err != nil {
		t.Fatal(err)
	}
	// Canonical SHA-384 vectors: big-endian origin count, origin digests,
	// sorted artifact IDs, parent counts and parent Commit digests.
	want := []string{
		"e77d3604bd4aaa77823e2d4b7d02b01497671c48d1538026d318a1ddd8c075cf15dfdcd4724c39fac70dda12f73d43c6",
		"2ea42168964d6d49d77405457fe053a365aa000659f64e3a908107af939a7791a440535b0488dde8e6df5d34abc27078",
	}
	proofs := r.Proofs()
	if len(proofs) != len(want) {
		t.Fatal(proofs)
	}
	for i, p := range proofs {
		if hex.EncodeToString(p.Shape[:]) != want[i] {
			t.Fatal(i, p)
		}
	}
	// The register must not retain aliases to the caller's edit or origin
	// slices, and the proof must be identical after receipt replay.
	c.Edits[0].Artifact[0] = 17
	c.Edits[0].Observed[0].Commit[0] = 19
	c.Origins[0][0] = 18
	if !slices.Equal(r.Proofs(), proofs) {
		t.Fatal("proof changed when caller mutated input")
	}
	next, err := ReplayReceipts(r.Receipts())
	if err != nil || !slices.Equal(next.Proofs(), proofs) {
		t.Fatal(err)
	}
}
