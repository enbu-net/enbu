package simulation

import (
	"fmt"
	"testing"
)

func TestAcceptanceEpochSurvivesReadmissionAndAuthorRemoval(t *testing.T) { //nolint:tparallel // its worlds run one after another: CI lanes own parallelism and -failfast stops before the next one
	t.Parallel()
	exploration(t)
	index := 0
	for _, profile := range []string{"", "frozen", "backward", "skewed"} {
		for _, admin := range []bool{false, true} {
			for _, after := range []bool{false, true} {
				for _, restart := range []bool{false, true} {
					index++
					if !ownsIndex(t, index-1) {
						continue
					}
					for seed := range uint64(4) {
						t.Run(fmt.Sprintf("%s/admin-%t/accepted-after-%t/restart-%t/seed-%d", profile, admin, after, restart, seed), func(t *testing.T) {
							exercise(t, seed, Plan{Devices: 3, Clock: profile, Acceptance: &AcceptanceCase{AfterReadmission: after, Restart: restart, Admin: admin}})
						})
					}
				}
			}
		}
	}
}

func TestAcceptanceEpochSmoke(t *testing.T) { //nolint:tparallel // its worlds run one after another: CI lanes own parallelism and -failfast stops before the next one
	t.Parallel()
	for _, after := range []bool{false, true} {
		t.Run(fmt.Sprintf("accepted-after-%t", after), func(t *testing.T) {
			exercise(t, 17, Plan{Devices: 3, Acceptance: &AcceptanceCase{AfterReadmission: after, Restart: true}})
		})
	}
}
