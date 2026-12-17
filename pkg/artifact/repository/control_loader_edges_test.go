package repository

import (
	"crypto/sha512"
	"encoding/binary"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/storage"
)

// Parent links are attacker-chosen until a Control verifies. A storage writer
// who lists wide records with absent parents must not exhaust the edge budget
// that the readable history needs; each such record is merely skipped.
func TestUnverifiedWideControlsDoNotExhaustEdgeBudget(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repo, tip := controlHistory(t, 2)
	controls, err := repo.OpenControls(ctx, artifact.Digest{})
	if err != nil {
		t.Fatal(err)
	}
	// Not a member: the links are read before any signature is checked.
	seed := make([]byte, signing.SoftwareSeedSize)
	seed[0] = 9
	signer, err := signing.NewSoftwareSigner(seed)
	if err != nil {
		t.Fatal(err)
	}
	defer signer.Close()
	const wide = 4096
	budget := newControlLoader(repo, newControls()).edgeBudget
	// Both independent records and a chain whose links are walked first.
	for _, chained := range []bool{false, true} {
		var previous artifact.Digest
		for n := range budget/wide + 1 {
			body := controls.Head.control
			body.Parents = make([]artifact.Digest, wide)
			for i := range body.Parents {
				var seed [17]byte
				binary.BigEndian.PutUint64(seed[:8], uint64(n))
				binary.BigEndian.PutUint64(seed[8:16], uint64(i))
				if chained {
					seed[16] = 1
				}
				body.Parents[i] = sha512.Sum384(seed[:])
				body.Parents[i][0] = 0xff
			}
			if previous != (artifact.Digest{}) {
				body.Parents[0] = previous
			}
			slices.SortFunc(body.Parents, artifact.CompareDigest)
			wire, id, err := body.Sign(signer)
			if err != nil {
				t.Fatal(err)
			}
			if err := publishManagement(ctx, repo.Store, storage.ArtifactControl, id, wire); err != nil {
				t.Fatal(err)
			}
			if chained {
				previous = id
			}
		}
	}
	for _, pin := range []artifact.Digest{{}, tip} {
		got, err := repo.OpenControls(ctx, pin)
		if err != nil || got.Head.ID() != tip {
			t.Fatalf("unverified wide records blocked the open (pin %x): %v", pin[:4], err)
		}
	}
}
