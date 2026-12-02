package simulation

import (
	"encoding/json"
	"fmt"
	"os"
	"testing"
)

type nightlyRegression struct {
	Name string
	Seed uint64
	Plan Plan
}

func nightlyRegressions(t *testing.T) []nightlyRegression {
	t.Helper()
	data, err := os.ReadFile("testdata/nightly-regressions.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []nightlyRegression
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) == 0 {
		t.Fatal("nightly regression corpus is empty")
	}
	// They were found checking every device after every step, which also
	// brought every device up to date; keep the states they found.
	for i := range cases {
		cases[i].Plan.CheckEvery = 1
	}
	return cases
}

// These plans come from full run 42316127227, without recorded private keys or
// old boundary outputs. Every run checks the model and creates a fresh strict
// replay, so changing the implementation cannot turn old outputs into an oracle.
func TestGeneratedTeamGroupNightlyRegressions(t *testing.T) {
	t.Parallel()
	exploration(t)
	for _, regression := range nightlyRegressions(t) {
		t.Run(regression.Name, func(t *testing.T) {
			t.Parallel()
			shardCase(t)
			exercise(t, regression.Seed, regression.Plan)
		})
	}
}

func TestGeneratedTeamGroupNightlyRegressionSmoke(t *testing.T) {
	t.Parallel()
	seen := map[uint64]bool{}
	for _, regression := range nightlyRegressions(t) {
		// Keep representative disjoint and edit/delete failures in ordinary CI.
		if regression.Seed != 256 && regression.Seed != 440 {
			continue
		}
		seen[regression.Seed] = true
		t.Run(regression.Name, func(t *testing.T) {
			t.Parallel()
			shardCase(t)
			exercise(t, regression.Seed, regression.Plan)
		})
	}
	if !seen[256] || !seen[440] {
		t.Fatal("nightly smoke regressions are missing from the corpus")
	}
}

func TestGeneratedTeamGroupsPreservePriorWork(t *testing.T) { //nolint:tparallel // its worlds run one after another: CI lanes own parallelism and -failfast stops before the next one
	t.Parallel()
	exploration(t)
	index := 0
	for devices := 3; devices <= 8; devices++ {
		for seed := range uint64(4) {
			index++
			if !ownsIndex(t, index-1) {
				continue
			}
			t.Run(fmt.Sprintf("devices-%d/seed-%d", devices, seed), func(t *testing.T) {
				actions := Generate(seed, 32, devices)
				groups := 0
				for _, action := range actions {
					if action.Kind == "team-group" {
						groups++
					}
				}
				if groups != 1 {
					t.Fatalf("generated %d team groups", groups)
				}
				exercise(t, seed, Plan{Devices: devices, Actions: actions})
			})
		}
	}
}

func TestGeneratedTeamGroupSmoke(t *testing.T) {
	t.Parallel()
	shardCase(t)
	exercise(t, 3, Plan{Devices: 3, Actions: Generate(3, 32, 3)})
}

// CI seed 17913170502171862805 reduced to these four operations. An
// observer had accepted the synchronizer's pre-removal head, which remained
// a sibling even though every observer initially read the same plaintext.
func TestGeneratedTeamGroupRetiredObserverSmoke(t *testing.T) {
	t.Parallel()
	shardCase(t)
	exercise(t, 17913170502171862805, Plan{
		Devices: 8, Scenario: "output-boundary-removed-hardlink",
		Actions: []Action{
			{Kind: "create-env", Device: 1, Environment: "env_2"},
			{Kind: "parallel", Device: 6, Parallel: &ConcurrentCase{Left: "delete", Right: "import", SameKey: true, Devices: []int{0, 2}}},
			{Kind: "team-group", Device: 1, Key: "TEAM_v_15_9580284031657808576", Value: "v_15_9580284031657808576"},
			{Kind: "parallel", Parallel: &ConcurrentCase{Left: "delete", Right: "import", Devices: []int{3, 2}}},
		},
	})
}

func TestGeneratedTeamGroupCISeed(t *testing.T) {
	t.Parallel()
	exploration(t)
	shardCase(t)
	const seed = 17913170502171862805
	exercise(t, seed, Plan{Devices: 8, Scenario: "output-boundary-removed-hardlink", Actions: Generate(seed, 32, 8)})
}
