package main

import (
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"
)

// jobSteps lists a job's steps, those of its parallel groups included.
func jobSteps(job *yaml.Node) []*yaml.Node {
	steps := []*yaml.Node{}
	for _, step := range field(job, "steps").Content {
		if group := field(step, "parallel"); group != nil {
			steps = append(steps, group.Content...)
			continue
		}
		steps = append(steps, step)
	}
	return steps
}

func usesAction(step *yaml.Node, name string) bool {
	uses := field(step, "uses")
	return uses != nil && uses.Value == "$/.github/actions/"+name
}

// A nightly failure once left Integration without a Go cache for a week, and
// every pull request compiled everything.
func TestFailedJobsOnMainStillSaveTheirGoCaches(t *testing.T) {
	t.Parallel()
	checked := 0
	const failed = "(failure() || cancelled()) && github.ref == 'refs/heads/main'"
	for _, name := range []string{"ci.yaml", "macos.yaml"} {
		checked += checkSaveGo(t, name, failed)
	}
	if checked < 2 {
		t.Fatal("no job sets up Go")
	}
}

func checkSaveGo(t *testing.T, workflow, condition string) int {
	t.Helper()
	jobs := field(readYAML(t, "../../.github/workflows/"+workflow), "jobs")
	checked := 0
	for i := 0; i < len(jobs.Content); i += 2 {
		steps := jobSteps(jobs.Content[i+1])
		uses := false
		for _, step := range steps {
			uses = uses || usesAction(step, "setup-go")
		}
		if !uses {
			continue
		}
		checked++
		last := steps[len(steps)-1]
		if !usesAction(last, "save-go") || field(last, "if").Value != condition {
			t.Errorf("%s loses its Go caches when a nightly run fails: end it with save-go", jobs.Content[i].Value)
		}
	}
	return checked
}

// The Go unit job leaves out the packages that other jobs run; each must be
// run by one.
func TestPackagesLeftOutOfTheGoUnitJobRunElsewhere(t *testing.T) {
	t.Parallel()
	jobs := field(readYAML(t, "../../.github/workflows/ci.yaml"), "jobs")
	commands := func(name string) string {
		var all strings.Builder
		for _, step := range jobSteps(field(jobs, name)) {
			if run := field(step, "run"); run != nil {
				all.WriteString(run.Value + "\n")
			}
		}
		return all.String()
	}
	if !strings.Contains(commands("test"), "task cli/test/unit/packages SKIP='/(test/simulation|pkg/artifact/repository)$'\n") {
		t.Fatal("the Go unit job leaves out other packages: check here that a job runs each")
	}
	race := commands("simulation-race")
	for _, task := range []string{"task simulation/test/race SHARD=${{ matrix.shard }} SHARDS=2", "task cli/test/unit/repository"} {
		if !strings.Contains(race, task) {
			t.Errorf("no job runs %s", task)
		}
	}
}

// GitHub took minutes to find a macOS runner, so nothing may wait for one
// before the nightly run on main.
func TestMacOSRunsOnlyNightlyOrByHand(t *testing.T) {
	t.Parallel()
	root := readYAML(t, "../../.github/workflows/macos.yaml")
	on := field(root, "on")
	if field(on, "schedule") == nil || field(on, "workflow_dispatch") == nil || len(on.Content) != 4 {
		t.Fatal("macOS must run nightly and by hand only")
	}
	if len(field(on, "schedule").Content) < 2 {
		t.Fatal("a night in which GitHub finds no macOS runner needs another try")
	}
	// The later tries wait for the earlier ones and skip a commit that passed.
	native := field(field(root, "jobs"), "native")
	if field(root, "concurrency") == nil || field(native, "needs") == nil || field(native, "if") == nil ||
		field(native, "if").Value != "needs.untested.outputs.run == 'true'" {
		t.Fatal("a commit that passed on macOS must not run there again the same night")
	}
}
