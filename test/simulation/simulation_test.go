package simulation

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func TestSimulationSmoke(t *testing.T) {
	t.Parallel()
	tape := NewTape(42, "smoke")
	runSeed(t, tape, 32)
	path := filepath.Join(t.TempDir(), "trace.json")
	artifactOK(t, tape.Save(path))
	replay, err := LoadTape(path)
	artifactOK(t, err)
	runSeed(t, replay, 0)
}

func TestReplay(t *testing.T) {
	t.Parallel()
	path := os.Getenv("ENBU_SIM_REPLAY")
	if path == "" {
		t.Skip("set ENBU_SIM_REPLAY to a recorded trace")
	}
	tape, err := LoadTape(path)
	artifactOK(t, err)
	runSeed(t, tape, 0)
}

func setting(t *testing.T, key string, fallback int) int {
	t.Helper()
	s := os.Getenv("ENBU_SIM_" + key)
	if s == "" {
		return fallback
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		t.Fatalf("invalid ENBU_SIM_%s: %q", key, s)
	}
	return n
}

func TestSimulation(t *testing.T) {
	t.Parallel()
	if os.Getenv("ENBU_SIM_EXPLORE") != "1" {
		t.Skip("set ENBU_SIM_EXPLORE=1")
	}
	lane, lanes := setting(t, "SHARD", 0), setting(t, "SHARDS", 1)
	steps, seeds := setting(t, "STEPS", 32), setting(t, "SEEDS", 1)
	if lane >= lanes || steps == 0 || seeds == 0 {
		t.Fatal("invalid lane, step or seed count")
	}
	var first uint64
	if raw := os.Getenv("ENBU_SIM_SEED"); raw != "" {
		var err error
		first, err = strconv.ParseUint(raw, 10, 64)
		artifactOK(t, err)
	}
	for i := range seeds {
		seed := first + uint64(lane) + uint64(i)*uint64(lanes)
		t.Run(fmt.Sprintf("seed-%d", seed), func(t *testing.T) {
			t.Parallel()
			explore(t, "generated", seed, steps)
		})
	}
}

func TestHistoricalSeeds(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("testdata/nightly-regressions.json")
	artifactOK(t, err)
	var history []struct {
		Name string
		Seed uint64
	}
	artifactOK(t, json.Unmarshal(raw, &history))
	if len(history) == 0 {
		t.Fatal("empty nightly regression set")
	}
	lane, lanes := setting(t, "SHARD", 0), setting(t, "SHARDS", 1)
	if lane >= lanes {
		t.Fatal("invalid lane")
	}
	seen := map[string]bool{}
	for i, entry := range history {
		if seen[entry.Name] || entry.Name == "" {
			t.Fatalf("invalid regression name %q", entry.Name)
		}
		seen[entry.Name] = true
		if os.Getenv("ENBU_SIM_EXHAUSTIVE") == "1" && i%lanes == lane {
			t.Run(entry.Name, func(t *testing.T) {
				t.Parallel()
				explore(t, "historical", entry.Seed, setting(t, "STEPS", 32))
			})
		}
	}
}

func explore(t *testing.T, group string, seed uint64, steps int) {
	t.Helper()
	tape := NewTape(seed, os.Getenv("GITHUB_SHA"))
	dir := os.Getenv("ENBU_SIM_ARTIFACTS")
	if dir != "" {
		dir = filepath.Join(dir, group)
		artifactOK(t, os.MkdirAll(dir, 0700))
		base := filepath.Join(dir, fmt.Sprintf("seed-%d", seed))
		journal, err := os.Create(base + ".jsonl")
		artifactOK(t, err)
		tape.Journal = journal
		t.Cleanup(func() {
			artifactOK(t, journal.Close())
			if t.Failed() {
				artifactOK(t, tape.Save(base+".json"))
			} else {
				artifactOK(t, os.Remove(journal.Name()))
			}
		})
	}
	runSeed(t, tape, steps)
}
