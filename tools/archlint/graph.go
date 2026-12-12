package main

import (
	"fmt"
	"slices"
	"strings"
)

func outsideGraph(pkg string) bool {
	return hasPathPrefix(pkg, testDir) || hasPathPrefix(pkg, "tools")
}

func localPackage(p string) (string, bool) {
	if p == module {
		return ".", true
	}
	return strings.CutPrefix(p, module+"/")
}

// All platforms and build tags contribute to the production graph. A
// test import must never keep a removed production dependency open.
func checkGraphUsage(files []file) []string {
	present := make(map[string]bool)
	used := make(map[string]map[string]bool)
	for _, f := range files {
		if f.test || outsideGraph(f.pkg) {
			continue
		}
		present[f.path] = true
		if used[f.pkg] == nil {
			used[f.pkg] = make(map[string]bool)
		}
		for _, imp := range f.imports {
			if target, ok := localPackage(imp.path); ok {
				used[f.pkg][target] = true
			}
		}
	}
	var violations []string
	for _, name := range artifactDecisions {
		if !present[artifactRepoPkg+"/"+name] {
			violations = append(violations, fmt.Sprintf("tools/archlint/rules.go: missing Artifact decision file %s, review its replacement", name))
		}
	}
	for _, pkg := range sortedKeys(graph) {
		if used[pkg] == nil {
			violations = append(violations, fmt.Sprintf("tools/archlint/rules.go: remove missing production package %s from graph", pkg))
			continue
		}
		for _, target := range graph[pkg] {
			if !used[pkg][target] {
				violations = append(violations, fmt.Sprintf("tools/archlint/rules.go: remove unused edge %s -> %s", pkg, target))
			}
		}
	}
	return violations
}

// checkGraph keeps the pinned graph itself within the layers.
func checkGraph() []string {
	var violations []string
	for _, from := range sortedKeys(graph) {
		for _, to := range graph[from] {
			if _, ok := graph[to]; !ok {
				violations = append(violations, fmt.Sprintf("tools/archlint/rules.go: graph lets %s import %s, which is not in graph", from, to))
				continue
			}
			lower := rank(to) < rank(from)
			bothPkg := hasPathPrefix(from, pkgDir) && hasPathPrefix(to, pkgDir) && from != to
			if !lower && !bothPkg {
				violations = append(violations, fmt.Sprintf("tools/archlint/rules.go: graph lets %s import %s, against the layers", from, to))
			}
			if slices.Contains(pure, from) && !slices.Contains(pure, to) && to != clockPkg {
				violations = append(violations, fmt.Sprintf("tools/archlint/rules.go: pure package %s may import only pure packages and pkg/clock, not %s", from, to))
			}
		}
	}
	return violations
}
