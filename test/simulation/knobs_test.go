package simulation

import (
	"os"
	"strings"
	"sync"
	"testing"
)

// knobs are what CI sets for the simulation's tests through the
// environment. A test changes them for itself and its subtests with
// setKnobs, never with t.Setenv, so it stays parallel.
type knobs struct {
	stride     string // ENBU_SIM_CASE_STRIDE
	shards     string // ENBU_SIM_SHARDS
	shard      string // ENBU_SIM_SHARD
	sha        string // GITHUB_SHA
	artifacts  string // ENBU_SIM_ARTIFACTS
	saveAll    bool   // ENBU_SIM_SAVE_ALL
	withoutGit bool   // the revision is not looked up with git
}

var processKnobs = sync.OnceValue(func() knobs {
	return knobs{
		stride:    os.Getenv("ENBU_SIM_CASE_STRIDE"),
		shards:    os.Getenv("ENBU_SIM_SHARDS"),
		shard:     os.Getenv("ENBU_SIM_SHARD"),
		sha:       os.Getenv("GITHUB_SHA"),
		artifacts: os.Getenv("ENBU_SIM_ARTIFACTS"),
		saveAll:   os.Getenv("ENBU_SIM_SAVE_ALL") == "1",
	}
})

// overrides holds the knobs tests set, by test name.
var overrides sync.Map

// setKnobs changes the knobs of t and its subtests.
func setKnobs(t *testing.T, change func(*knobs)) {
	t.Helper()
	k := knobsOf(t)
	change(&k)
	overrides.Store(t.Name(), k)
	t.Cleanup(func() { overrides.Delete(t.Name()) })
}

// knobsOf are the knobs of t: those of the closest test above it, t
// included, that set some, else the process's.
func knobsOf(t *testing.T) knobs {
	t.Helper()
	for name := t.Name(); ; {
		if k, ok := overrides.Load(name); ok {
			return k.(knobs)
		}
		i := strings.LastIndex(name, "/")
		if i < 0 {
			return processKnobs()
		}
		name = name[:i]
	}
}
