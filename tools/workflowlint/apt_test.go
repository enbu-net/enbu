package main

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// Every package set a job installs must be one the toolchain workflow
// publishes, or every job using it would fall back to the Ubuntu archive.
func TestToolchainPublishesEveryAptPackageSet(t *testing.T) {
	t.Parallel()
	script, err := os.ReadFile("../../.github/actions/apt-packages/bundle.sh")
	if err != nil {
		t.Fatal(err)
	}
	var defined []string
	for _, m := range regexp.MustCompile(`(?m)^  ([a-z]+)\) packages=`).FindAllStringSubmatch(string(script), -1) {
		defined = append(defined, m[1])
	}
	slices.Sort(defined)

	toolchain := readYAML(t, "../../.github/workflows/toolchain.yaml")
	matrix := field(field(field(field(toolchain, "jobs"), "apt"), "strategy"), "matrix")
	var published []string
	for _, set := range field(matrix, "set").Content {
		published = append(published, set.Value)
	}
	slices.Sort(published)
	if !slices.Equal(defined, published) {
		t.Fatalf("bundle.sh defines %v, toolchain.yaml publishes %v", defined, published)
	}

	used := map[string]bool{}
	files, err := filepath.Glob("../../.github/workflows/*.yaml")
	if err != nil {
		t.Fatal(err)
	}
	use := regexp.MustCompile(`uses: \$/\.github/actions/apt-packages\n(?:\s+if: .*\n)?\s+with:\n\s+set: (\S+)`)
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), "desktop-deps") {
			t.Fatalf("%s still uses desktop-deps", file)
		}
		for _, m := range use.FindAllStringSubmatch(string(data), -1) {
			used[m[1]] = true
		}
	}
	if len(used) == 0 {
		t.Fatal("no workflow installs an apt package set")
	}
	for set := range used {
		if !slices.Contains(published, set) {
			t.Fatalf("workflows install set %q that toolchain.yaml does not publish", set)
		}
	}
}
