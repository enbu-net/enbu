package artifact

import (
	"errors"
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"
)

func TestGeneratedArtifactHistoriesConverge(t *testing.T) {
	t.Parallel()
	for seed := uint64(1); seed <= 64; seed++ {
		rng := rand.New(rand.NewPCG(seed, 0))
		history, expected := generatedHistory(rng)
		for range 12 {
			var live Register
			pending := rng.Perm(len(history))
			for len(pending) > 0 {
				count := len(pending)
				pending = slices.DeleteFunc(pending, func(i int) bool {
					entry := history[i]
					err := live.ApplyVerified(entry.id, entry.changes)
					if err != nil && !errors.Is(err, ErrDependency) {
						t.Fatalf("seed %d: %v", seed, err)
					}
					return err == nil
				})
				if count == len(pending) {
					t.Fatalf("seed %d: dependencies did not converge", seed)
				}
			}
			if !reflect.DeepEqual(live.live, expected) {
				t.Fatalf("seed %d: wrong candidate set", seed)
			}
		}
	}
}

type generatedCommit struct {
	id      Digest
	changes *Changes
}

func generatedHistory(rng *rand.Rand) ([]generatedCommit, map[ID]map[Digest]bool) {
	history := make([]generatedCommit, 0, 16)
	seen := map[ID][]byte{}
	expected := map[ID]map[Digest]bool{}
	for n := byte(1); n <= 16; n++ {
		var changeset []Change
		for a := byte(1); a <= 3; a++ {
			if a != 1 && rng.IntN(3) == 0 {
				continue
			}
			id := ID{a}
			var parents []byte
			for _, candidate := range seen[id] {
				if rng.IntN(4) == 0 {
					parents = append(parents, candidate)
				}
			}
			var value *Artifact
			if rng.IntN(3) != 0 {
				value = inline([]byte{a, n})
			}
			changeset = append(changeset, edit(a, value, parents...))
			seen[id] = append(seen[id], n)
			if expected[id] == nil {
				expected[id] = map[Digest]bool{}
			}
			expected[id][Digest{n}] = true
			for _, v := range parents {
				delete(expected[id], Digest{v})
			}
		}
		history = append(history, generatedCommit{id: Digest{n}, changes: changes(changeset...)})
	}
	return history, expected
}
