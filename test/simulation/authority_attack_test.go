package simulation

import (
	"fmt"
	"testing"
)

func TestAuthorityAttackSmoke(t *testing.T) {
	t.Parallel()
	for _, attack := range AuthorityAttacks {
		t.Run(attack, func(t *testing.T) { t.Parallel(); exercise(t, 37, Plan{Devices: 3, AuthorityAttack: attack}) })
	}
}
func TestAuthorityAttackMatrix(t *testing.T) {
	t.Parallel()
	exploration(t)
	index := 0
	for _, attack := range AuthorityAttacks {
		for _, profile := range []string{"", "frozen", "backward", "skewed"} {
			for seed := range uint64(4) {
				index++
				if !ownsIndex(t, index-1) {
					continue
				}
				t.Run(fmt.Sprintf("%s/%s/seed-%d", attack, profile, seed), func(t *testing.T) {
					t.Parallel()
					exercise(t, seed, Plan{Devices: 3, Clock: profile, AuthorityAttack: attack})
				})
			}
		}
	}
}
