package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"
)

// pull_request_target runs with a write token from the base branch, so the
// workflow that cancels a closed pull request's runs must stay inert: only the
// closed event, only actions: write, and no step that checks out or runs the
// pull request's code.
func TestCancelClosedRunsNoPullRequestCode(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("../../.github/workflows", "cancel-closed.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	root := doc.Content[0]
	on := field(root, "on")
	if len(on.Content) != 2 || on.Content[0].Value != "pull_request_target" {
		t.Fatal("cancel-closed must trigger on pull_request_target alone")
	}
	types := field(on.Content[1], "types")
	if types == nil || len(types.Content) != 1 || types.Content[0].Value != "closed" {
		t.Fatal("cancel-closed must run only when a pull request closes")
	}
	perms := field(root, "permissions")
	if perms == nil || len(perms.Content) != 2 || perms.Content[0].Value != "actions" || perms.Content[1].Value != "write" {
		t.Fatal("cancel-closed must hold actions: write and nothing else")
	}
	jobs := field(root, "jobs")
	for i := 1; i < len(jobs.Content); i += 2 {
		for _, step := range field(jobs.Content[i], "steps").Content {
			if uses := field(step, "uses"); uses != nil {
				t.Fatalf("cancel-closed must not use actions (%s)", uses.Value)
			}
			if run := field(step, "run"); run != nil && strings.Contains(run.Value, "github.event.pull_request") {
				t.Fatal("pass pull request fields through env, never into the script")
			}
		}
	}
}
