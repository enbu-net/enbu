package main

import (
	"go/build"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"
)

// Scenario tags exist only in the CLI mocks and scenario harness. Re-running
// unrelated app/desktop/core/DST tests with that tag repeats the unit job.
// Any newly tagged package must be added explicitly, even if its tagged file is
// only a helper/init function: it could change the behavior of ordinary tests.
func TestScenarioTargetsCoverEveryScenarioTaggedPackage(t *testing.T) {
	root := readYAML(t, "../../Taskfile.yaml")
	target := field(field(root, "tasks"), "cli/test/scenario")
	packages := map[string]bool{}
	for _, cmd := range field(target, "cmds").Content {
		if strings.HasPrefix(cmd.Value, "go test ") {
			for arg := range strings.FieldsSeq(cmd.Value) {
				if after, ok := strings.CutPrefix(arg, "./"); ok {
					packages[after] = true
				}
			}
		}
	}
	if packages["..."] || len(packages) == 0 {
		t.Fatal("scenario suite repeats all unit/DST packages or has no target")
	}
	base := build.Default
	base.BuildTags = append(append([]string(nil), base.BuildTags...), "fixture")
	scenario := base
	scenario.BuildTags = append(append([]string(nil), base.BuildTags...), "scenario")
	scanned := 0
	err := filepath.WalkDir("../..", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			switch entry.Name() {
			case ".git", ".tmp", ".kotowari", "node_modules", "vendor":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, "_test.go") {
			return nil
		}
		included, err := scenario.MatchFile(filepath.Dir(path), entry.Name())
		if err != nil || !included {
			return err
		}
		included, err = base.MatchFile(filepath.Dir(path), entry.Name())
		if err != nil || included {
			return err
		}
		scanned++
		relative, err := filepath.Rel("../..", filepath.Dir(path))
		if err != nil {
			return err
		}
		if !packages[filepath.ToSlash(relative)] {
			t.Errorf("scenario-tagged package %s is omitted: %s", relative, path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if scanned == 0 {
		t.Fatal("no scenario-tagged files were inspected")
	}
}

// Pull requests are the checks; a merge must not queue the same jobs again,
// and a newer push must replace the run of the push before it.
func TestPullRequestChecksDoNotRunAgainOnMainAndCancelSupersededRuns(t *testing.T) {
	for _, name := range []string{"ci.yaml", "preview.yaml", "actionlint.yaml"} {
		t.Run(name, func(t *testing.T) {
			root := readYAML(t, "../../.github/workflows/"+name)
			if field(field(root, "on"), "push") != nil {
				t.Fatal("main pushes repeat the pull request checks")
			}
			concurrency := field(root, "concurrency")
			// Workflows that also run on main cancel only pull request runs, so a
			// manual run and the nightly one do not cancel each other.
			want := "true"
			if field(field(root, "on"), "schedule") != nil {
				want = "${{ github.event_name == 'pull_request' }}"
			}
			if cancel := field(concurrency, "cancel-in-progress"); cancel == nil || cancel.Value != want {
				t.Fatalf("cancel-in-progress must be %s", want)
			}
			group := field(concurrency, "group")
			if group == nil || !strings.Contains(group.Value, "github.event.pull_request.number || github.ref") {
				t.Fatal("runs of one pull request do not share a concurrency group")
			}
		})
	}
}

// jobNeeds lists a job's needs, written as one name or as a list.
func jobNeeds(job *yaml.Node) []string {
	needs := field(job, "needs")
	switch {
	case needs == nil:
		return nil
	case needs.Kind == yaml.ScalarNode:
		return []string{needs.Value}
	}
	out := make([]string, 0, len(needs.Content))
	for _, n := range needs.Content {
		out = append(out, n.Value)
	}
	return out
}

// A job that starts without needs must wait for the changes job, or a
// docs-only pull request runs it anyway.
func TestCIJobsFollowTheChangesSelection(t *testing.T) {
	jobs := field(readYAML(t, "../../.github/workflows/ci.yaml"), "jobs")
	for i := 0; i < len(jobs.Content); i += 2 {
		name, job := jobs.Content[i].Value, jobs.Content[i+1]
		needs := jobNeeds(job)
		if name == "changes" || name == "status-check" || name == "renovate-config" || len(needs) > 0 && needs[0] != "changes" {
			continue
		}
		condition := field(job, "if")
		if len(needs) != 1 || condition == nil || !strings.HasPrefix(condition.Value, "needs.changes.outputs.") {
			t.Fatalf("%s runs regardless of the changed paths", name)
		}
	}
}

// Closing a pull request must cancel its checks without a runner: a cancelling
// job would wait in the same jammed queue as the runs it cancels. A closed
// event joins the PR's concurrency group with a run whose jobs all skip.
func TestClosingAPullRequestCancelsItsRunsWithoutARunner(t *testing.T) {
	const notClosed = "github.event.action != 'closed'"
	const prOnly = "${{ github.event_name == 'pull_request' }}"
	// The group is what does the cancelling: the closed run must land in the
	// same group as the runs of its pull request (DST: its branch's push runs).
	concurrency := map[string][2]string{
		"ci.yaml":      {"ci-${{ github.event.pull_request.number || github.ref }}", prOnly},
		"preview.yaml": {"preview-${{ github.event.pull_request.number || github.ref }}", "true"},
		"simulation.yaml": {
			"simulation-${{ github.event_name == 'pull_request' && format('push-refs/heads/{0}', github.head_ref) || format('{0}-{1}', github.event_name, github.ref) }}",
			"${{ github.event_name == 'push' || github.event_name == 'pull_request' }}",
		},
	}
	for name, want := range concurrency {
		t.Run(name, func(t *testing.T) {
			root := readYAML(t, "../../.github/workflows/"+name)
			closed := false
			for _, n := range field(field(field(root, "on"), "pull_request"), "types").Content {
				closed = closed || n.Value == "closed"
			}
			if !closed {
				t.Fatal("closing a pull request leaves its runs queued")
			}
			group, cancel := field(field(root, "concurrency"), "group"), field(field(root, "concurrency"), "cancel-in-progress")
			if group == nil || group.Value != want[0] {
				t.Fatalf("the closed run does not join the group of the runs it must cancel: want %q", want[0])
			}
			if cancel == nil || cancel.Value != want[1] {
				t.Fatalf("the closed run cannot cancel the runs of its group: want cancel-in-progress %q", want[1])
			}
			jobs := field(root, "jobs")
			for i := 0; i < len(jobs.Content); i += 2 {
				job := jobs.Content[i+1]
				condition := field(job, "if")
				if len(jobNeeds(job)) > 0 && (condition == nil || !strings.HasPrefix(condition.Value, "always()")) {
					continue // skipped with the jobs it needs
				}
				if condition == nil || !strings.Contains(condition.Value, notClosed) {
					t.Fatalf("%s takes a runner when the pull request closes", jobs.Content[i].Value)
				}
			}
		})
	}
}

// CI already runs every coverage suite on each pull request, so coverage must
// not run them a second time there: it is a nightly report, also run by hand.
func TestCoverageRunsOnlyNightlyAndByHand(t *testing.T) {
	on := field(readYAML(t, "../../.github/workflows/tobari.yaml"), "on")
	for i := 0; i < len(on.Content); i += 2 {
		if event := on.Content[i].Value; event != "schedule" && event != "workflow_dispatch" {
			t.Fatalf("coverage runs on %s", event)
		}
	}
	if field(on, "workflow_dispatch") == nil {
		t.Fatal("coverage cannot be run by hand")
	}
	schedule := field(on, "schedule")
	if schedule == nil || len(schedule.Content) != 1 {
		t.Fatal("coverage needs exactly one nightly schedule")
	}
	cron := strings.Fields(field(schedule.Content[0], "cron").Value)
	if len(cron) != 5 || cron[2] != "*" || cron[3] != "*" || cron[4] != "*" {
		t.Fatalf("coverage schedule %v is not daily", cron)
	}
}

func TestGoCoverageDoesNotDependOnReactTestResults(t *testing.T) {
	root := readYAML(t, "../../.github/workflows/tobari.yaml")
	jobs := field(root, "jobs")
	for _, name := range []string{"unit", "scenario", "frontend"} {
		job := field(jobs, name)
		needs := field(job, "needs")
		if needs == nil || len(needs.Content) != 1 || needs.Content[0].Value != "embed" {
			t.Fatalf("%s must wait only for the shared build", name)
		}
		download := false
		for _, step := range field(job, "steps").Content {
			if uses := field(step, "uses"); uses != nil && strings.HasPrefix(uses.Value, "actions/download-artifact@") {
				with := field(step, "with")
				download = field(with, "name").Value == "coverage-embed" && field(with, "path").Value == "web"
			}
		}
		if !download || field(field(job, "env"), "ENBU_FRONTEND_PREBUILT").Value != "1" {
			t.Fatalf("%s lacks the shared bundle before skipping its frontend build", name)
		}
	}
	embed := field(jobs, "embed")
	if embed == nil || field(embed, "needs") != nil {
		t.Fatal("embed build must not wait for coverage tests")
	}
	bundle, routes, build := false, false, false
	for _, step := range field(embed, "steps").Content {
		if run := field(step, "run"); run != nil {
			build = build || run.Value == "task frontend/build/desktop"
			if strings.Contains(run.Value, "test") {
				t.Fatal("a test failure can suppress independent Go coverage")
			}
		}
		if uses := field(step, "uses"); uses != nil && strings.HasPrefix(uses.Value, "actions/upload-artifact@") {
			paths := field(field(step, "with"), "path").Value
			bundle = strings.Contains(paths, "web/dist")
			routes = strings.Contains(paths, "web/src/routeTree.gen.ts")
		}
	}
	if !build || !bundle || !routes {
		t.Fatal("shared coverage artifact lacks its bundle or generated router")
	}
}
