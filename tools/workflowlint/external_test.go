package main

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Jobs take their tools from GHCR (the toolchain workflow's bundles and
// mirrors), the Go module proxy, the runner image or caches, never from a
// package manager or a download site on every run: those failed jobs
// whenever they were down. Only the toolchain workflow, which publishes the
// copies, downloads from them.
func TestJobsDownloadNothingFromPackageManagers(t *testing.T) {
	t.Parallel()
	files, err := filepath.Glob("../../.github/workflows/*.yaml")
	if err != nil {
		t.Fatal(err)
	}
	actions, err := filepath.Glob("../../.github/actions/*/action.yaml")
	if err != nil {
		t.Fatal(err)
	}
	files = append(files, actions...)
	// CI invokes these scripts; scan their commands as well as the callers.
	files = append(files, "../../desktop/smoke/stage-macos.sh", "../../desktop/smoke/stage-windows.ps1")
	forbidden := regexp.MustCompile(`\b(choco|brew|npx|wget|pipx)\s|\b(npm|pip3?|gem|cargo)["']?\s+install\b|playwright install|gh release download|actions/setup-(node|python|java)@|goccy/tobari-action/setup@`)
	download := regexp.MustCompile(`\b(curl|Invoke-WebRequest|Invoke-RestMethod)\b`)
	allowed := regexp.MustCompile(`ghcr\.io|localhost|ACTIONS_ID_TOKEN_REQUEST_URL`)
	checked := 0
	for _, file := range files {
		if filepath.Base(file) == "toolchain.yaml" {
			continue
		}
		data := readWorkflowText(t, file)
		// A command continued on the next line is checked whole.
		text := regexp.MustCompile("[`\\\\]\n").ReplaceAllString(data, " ")
		for n, line := range strings.Split(text, "\n") {
			if strings.HasPrefix(strings.TrimSpace(line), "#") {
				continue
			}
			if forbidden.MatchString(line) || download.MatchString(line) && !allowed.MatchString(line) {
				t.Errorf("%s:%d (lines joined) downloads from outside GHCR on every run: %s", file, n+1, strings.TrimSpace(line))
			}
		}
		checked++
	}
	if checked < 10 {
		t.Fatalf("checked only %d workflow and action files", checked)
	}
}
