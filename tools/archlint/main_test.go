package main

import (
	"slices"
	"strings"
	"testing"
)

func TestImportRules(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, path, source, diagnostic string
	}{
		{
			name: "a standard-library-only package must still be reviewed",
			path: "pkg/other/standalone.go", source: `package other; import "bytes"`, diagnostic: "not in the pinned graph",
		}, {
			name: "a package without imports must be pinned",
			path: "app/parallel/types.go", source: `package parallel; type State struct{}`, diagnostic: "not in the pinned graph",
		}, {
			name: "a new root cannot bypass the layers",
			path: "extra/code.go", source: `package extra`, diagnostic: "not in the pinned graph",
		}, {
			name: "test-only packages are independent",
			path: "extra/code_test.go", source: `package extra`,
		}, {
			name: "a register cannot read wall time",
			path: "pkg/artifact/timestamp.go", source: `package artifact; import "time"`, diagnostic: "may not import time",
		}, {
			name: "causal order cannot draw randomness",
			path: "pkg/artifact/internal/causal/nonce.go", source: `package causal; import "crypto/rand"`, diagnostic: "may not import crypto/rand",
		}, {
			name: "a third-party storage client is not a pure decision",
			path: "pkg/artifact/remote.go", source: `package artifact; import reg "oras.land/oras-go/v2/registry"`, diagnostic: "may not import oras.land",
		}, {
			name: "artifact frames use the canonical encoding",
			path: "pkg/artifact/encode.go", source: `package artifact; import "github.com/fxamacker/cbor/v2"`,
		}, {
			name: "an edge in the graph is allowed",
			path: "app/artifact_apply.go", source: `package app; import "github.com/enbu-net/enbu/pkg/artifact"`,
		},
		{
			name: "causal replay cannot acquire a Store",
			path: "pkg/artifact/internal/causal/order.go", source: `package causal; import "github.com/enbu-net/enbu/pkg/storage"`,
			diagnostic: "pkg/artifact/internal/causal may not import pkg/storage",
		},
		{
			name: "causal replay cannot import an adapter",
			path: "pkg/artifact/internal/causal/other.go", source: `package causal; import "net/http"`,
			diagnostic: "may not import net/http",
		},
		{
			name: "artifact decisions cannot acquire a Store",
			path: "pkg/artifact/register.go", source: `package artifact; import "github.com/enbu-net/enbu/pkg/storage"`,
			diagnostic: "artifact protocol decisions may not import pkg/storage",
		},
		{
			name: "artifact decision cannot reach storage through its receiver",
			path: "pkg/artifact/proof.go", source: `package artifact; func (w *Workspace) bad() { _ = w.repo.Store.FetchHead }`,
			diagnostic: "artifact protocol decisions may not access the repository or Store",
		},
		{
			name: "a new register file cannot depend on repository I/O",
			path: "pkg/artifact/new.go", source: `package artifact; import "github.com/enbu-net/enbu/pkg/artifact/repository"`,
			diagnostic: "pkg/artifact may not import pkg/artifact/repository",
		},
		{
			name: "Control decisions stay pure in the repository",
			path: "pkg/artifact/repository/control_index.go", source: `package repository; import "github.com/enbu-net/enbu/pkg/storage"`,
			diagnostic: "artifact protocol decisions may not import pkg/storage",
		},
		{
			name: "CLI must go through app to open an artifact repository",
			path: "cli/edit.go", source: `package cli; import "github.com/enbu-net/enbu/pkg/artifact/repository"`,
			diagnostic: "cli may not import pkg/artifact/repository",
		},
		{
			name: "artifact orchestration can pass a Store",
			path: "pkg/artifact/repository/staging.go", source: `package repository; import "github.com/enbu-net/enbu/pkg/storage"`,
		},
		{
			name: "an edge outside the graph is refused",
			path: "pkg/merge/merge.go", source: `package merge; import "github.com/enbu-net/enbu/pkg/storage"`,
			diagnostic: "pkg/merge may not import pkg/storage",
		},
		{
			name: "a lower layer may not import a higher one",
			path: "app/artifact_apply.go", source: `package app; import "github.com/enbu-net/enbu/cli"`,
			diagnostic: "app may not import cli",
		},
		{
			name: "a new package must join the graph",
			path: "pkg/newthing/x.go", source: `package newthing; import "github.com/enbu-net/enbu/pkg/clock"`,
			diagnostic: "package pkg/newthing is not in the pinned graph",
		},
		{
			name: "a pure package may not touch the file system",
			path: "pkg/dotenv/read.go", source: `package dotenv; import "os"`,
			diagnostic: "pkg/dotenv is a pure package and may not import os",
		},
		{
			name: "a pure package may not reach the network through a subpackage",
			path: "pkg/merge/x.go", source: `package merge; import "net/http"`,
			diagnostic: "may not import net/http",
		},
		{
			name: "a pure package's test may use files",
			path: "pkg/dotenv/read_test.go", source: `package dotenv; import "os"`,
		},
		{
			name: "only reviewed files start processes",
			path: "app/hook.go", source: `package app; import "os/exec"`,
			diagnostic: "starts a process",
		},
		{
			name: "a reviewed file may start a process",
			path: "cli/run.go", source: `package cli; import "os/exec"`,
		},
		{
			name: "only reviewed files use unsafe",
			path: "pkg/artifact/x.go", source: `package artifact; import "unsafe"`,
			diagnostic: "imports unsafe",
		},
		{
			name: "production code may not import testing",
			path: "app/x.go", source: `package app; import "testing"`,
			diagnostic: "imports testing",
		},
		{
			name: "a test helper package may import testing",
			path: "app/apptest/x.go", source: `package apptest; import "testing"`,
		},
		{
			name: "production code may not use math/rand",
			path: "pkg/artifact/x.go", source: `package artifact; import "math/rand/v2"`,
			diagnostic: "use crypto/rand",
		},
		{
			name: "a simulation may use seeded randomness",
			path: "test/simulation/x.go", source: `package simulation; import "math/rand/v2"`,
		},
		{
			name: "a test may use test helpers and lower layers",
			path: "cli/x_test.go", source: `package cli; import ("github.com/enbu-net/enbu/app/apptest"; "github.com/enbu-net/enbu/test/simulation"; "github.com/enbu-net/enbu/pkg/artifact")`,
		},
		{
			name: "a test may not import a higher layer",
			path: "pkg/artifact/x_test.go", source: `package artifact; import "github.com/enbu-net/enbu/app"`,
			diagnostic: "a test of pkg/artifact may not import app",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f, err := parseFile(tc.path, []byte(tc.source))
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, v := range check([]file{f}) {
				if strings.HasPrefix(v, tc.path+":") {
					got = append(got, v)
				}
			}
			joined := strings.Join(got, "\n")
			if tc.diagnostic == "" && len(got) > 0 {
				t.Fatalf("unexpected violations:\n%s", joined)
			}
			if tc.diagnostic != "" && !strings.Contains(joined, tc.diagnostic) {
				t.Fatalf("want %q in:\n%s", tc.diagnostic, joined)
			}
		})
	}
}

func TestFileLength(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("var _ = 1\n", maxCodeLines)
	commented := "package x\n" + strings.Repeat("// comment\n\n", 2*maxCodeLines) + long[:len(long)-len("var _ = 1\n")]
	for _, tc := range []struct {
		name, path, source, diagnostic string
	}{
		{name: "comments and blank lines do not count", path: "pkg/merge/x.go", source: commented},
		{name: "production code over the limit", path: "pkg/merge/x.go", source: "package x\n" + long, diagnostic: "more than 300"},
		{name: "a test has a higher limit", path: "pkg/x/x_test.go", source: "package x\n" + long},
		{name: "simulation code is test code", path: "test/simulation/x.go", source: "package simulation\n" + long},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f, err := parseFile(tc.path, []byte(tc.source))
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, v := range check([]file{f}) {
				if strings.HasPrefix(v, tc.path) {
					got = append(got, v)
				}
			}
			if tc.diagnostic == "" && len(got) > 0 {
				t.Fatalf("unexpected: %v", got)
			}
			if tc.diagnostic != "" && !strings.Contains(strings.Join(got, "\n"), tc.diagnostic) {
				t.Fatalf("want %q in %v", tc.diagnostic, got)
			}
		})
	}
}

func TestCodeLinesCountsMultilineLiterals(t *testing.T) {
	t.Parallel()
	src := "package x\n\n// doc\nvar s = `a\nb\nc`\n/* block\ncomment */\n"
	if got := codeLines([]byte(src)); got != 4 {
		t.Fatalf("codeLines = %d, want 4", got)
	}
}

func TestGraphFollowsLayers(t *testing.T) {
	t.Parallel()
	if violations := checkGraph(); len(violations) > 0 {
		t.Fatal(strings.Join(violations, "\n"))
	}
	for _, p := range pure {
		if _, ok := graph[p]; !ok {
			t.Errorf("pure package %s is not in graph", p)
		}
	}
	for _, h := range testHelpers {
		if !slices.Contains(sortedKeys(graph), h) {
			t.Errorf("test helper %s is not in graph", h)
		}
	}
}

func TestRepositoryFollowsTheRules(t *testing.T) {
	t.Parallel()
	files, err := load("../..")
	if err != nil {
		t.Fatal(err)
	}
	if violations := check(files); len(violations) > 0 {
		t.Fatal(strings.Join(violations, "\n"))
	}
}

func TestEnvironmentReads(t *testing.T) {
	t.Parallel()
	const diagnostic = "reads the environment"
	for _, tc := range []struct {
		name, path, source string
		refused            bool
	}{
		{name: "production code may not read a variable", path: "app/x.go", source: `package app; import "os"; var _ = os.Getenv("X")`, refused: true},
		{name: "a renamed os import is seen", path: "app/x.go", source: `package app; import sys "os"; var _, _ = sys.LookupEnv("X")`, refused: true},
		{name: "passing os.Environ along reads it", path: "pkg/artifact/x.go", source: `package artifact; import "os"; var _ = os.Environ`, refused: true},
		{name: "a reviewed file may read one", path: "pkg/storage/s3/s3.go", source: `package s3; import "os"; var _ = os.Getenv("AWS_REGION")`},
		{name: "a test may read one", path: "app/x_test.go", source: `package app; import "os"; var _ = os.Getenv("X")`},
		{name: "a simulation may read one", path: "test/simulation/x.go", source: `package simulation; import "os"; var _ = os.Getenv("X")`},
		{name: "another package's Getenv is not the environment", path: "app/x.go", source: `package app; import "github.com/enbu-net/enbu/pkg/config"; var _ = config.Getenv`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f, err := parseFile(tc.path, []byte(tc.source))
			if err != nil {
				t.Fatal(err)
			}
			joined := strings.Join(check([]file{f}), "\n")
			if got := strings.Contains(joined, diagnostic); got != tc.refused {
				t.Fatalf("refused = %t, want %t:\n%s", got, tc.refused, joined)
			}
		})
	}
}

func TestEnvFilesExist(t *testing.T) {
	t.Parallel()
	joined := strings.Join(check(nil), "\n")
	if !strings.Contains(joined, "envFiles lists pkg/storage/s3/s3.go, which reads no environment variable") {
		t.Fatalf("a stale envFiles entry was not reported:\n%s", joined)
	}
}

func TestGraphTracksOnlyProductionImports(t *testing.T) {
	t.Parallel()
	const target = "pkg/fsutil"
	const stale = "unused edge pkg/config -> pkg/fsutil"
	files := []file{
		{pkg: "pkg/config", path: "pkg/config/config.go"},
		{pkg: "pkg/config", path: "pkg/config/config_test.go", test: true, imports: []importAt{{path: module + "/" + target}}},
	}
	diagnostics := func() string { return strings.Join(checkGraphUsage(files), "\n") }
	if !strings.Contains(diagnostics(), stale) {
		t.Fatal("test import kept production access open")
	}
	if !strings.Contains(diagnostics(), "missing production package "+target) {
		t.Fatal("left a removed package in graph")
	}
	files = append(files, file{pkg: "pkg/config", path: "pkg/config/config_darwin.go", imports: []importAt{{path: module + "/" + target}}})
	if strings.Contains(diagnostics(), stale) {
		t.Fatal("ignored a platform-specific production import")
	}
}

func TestDecisionRulesFollowFileMoves(t *testing.T) {
	t.Parallel()
	name := artifactDecisions[0]
	f := file{pkg: artifactRepoPkg, path: artifactRepoPkg + "/" + name}
	missing := "missing Artifact decision file " + name
	if !strings.Contains(strings.Join(checkGraphUsage(nil), "\n"), missing) ||
		strings.Contains(strings.Join(checkGraphUsage([]file{f}), "\n"), missing) {
		t.Fatal("decision file inventory did not follow production sources")
	}
}
