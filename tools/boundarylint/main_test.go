package main

import (
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestBoundaryRules(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, layer, path, source, diagnostic string
	}{
		{
			name:  "a desktop service cannot bypass the app layer",
			layer: "desktop", path: "desktop/service.go",
			source:     `package desktop; import wire "github.com/enbu-net/enbu/pkg/artifact/repository"`,
			diagnostic: "route workspace storage and signed history through app",
		},
		{
			name:  "a CLI command can use app",
			layer: "cli", path: "cli/pull.go",
			source: `package cli; import "github.com/enbu-net/enbu/app"`,
		},
		{
			name:  "an unrelated package name is permitted",
			layer: "desktop", path: "desktop/copy.go",
			source: `package desktop; import "example.com/repository"`,
		},
		{
			name:  "app cannot delete a publication",
			layer: "app", path: "app/artifact_retention.go",
			source:     `package app; func cleanup(){_ = store.Delete(ctx, kind, rev)}`,
			diagnostic: "physical storage deletion",
		},
		{
			name:  "only the inventory deletion is allowed",
			layer: repositoryLayer, path: repositoryLayer + "/retention.go",
			source: `package repository; func (w *Workspace) PruneAt(){_ = w.repo.Store.Delete(ctx,job.Kind,address(job.ID))}`,
		},
		{
			name:  "an unverified ID cannot replace an inventory entry",
			layer: repositoryLayer, path: repositoryLayer + "/retention.go",
			source:     `package repository; func (w *Workspace) PruneAt(){_ = w.repo.Store.Delete(ctx, job.Kind,address(other.ID))}`,
			diagnostic: "physical storage deletion",
		},
		{
			name:  "a helper cannot capture a deletion method",
			layer: repositoryLayer, path: repositoryLayer + "/retention.go",
			source:     `package repository; func helper(){del:=store.Delete; del(ctx)}`,
			diagnostic: "physical storage deletion",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			files := token.NewFileSet()
			file, err := parser.ParseFile(files, tc.path, tc.source, parser.SkipObjectResolution)
			if err != nil {
				t.Fatal(err)
			}
			got := inspect(files, file, tc.layer, tc.path)
			if tc.diagnostic == "" && len(got) != 0 || tc.diagnostic != "" && (len(got) != 1 || !strings.Contains(got[0], tc.diagnostic)) {
				t.Fatalf("got %v, want %q", got, tc.diagnostic)
			}
		})
	}
}

func TestCommandRejectsBoundaryViolations(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	for _, dir := range []string{"app", "cli", "desktop/nested", repositoryLayer} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for name, source := range map[string]string{
		"app/deletion.go":     "package app; var cleanup = func() { del := store.Delete; del(ctx) }",
		"app/ignored_test.go": "package app; var ignored = store.Delete",
		"desktop/nested/wire.go": `package nested
import storageAlias "github.com/enbu-net/enbu/pkg/storage"
import oci "oras.land/oras-go/v2/registry"
import s3 "github.com/minio/minio-go/v7"`,
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(source), 0600); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.CommandContext(t.Context(), "go", "run", ".", root)
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatal("command accepted boundary violations")
	}
	got := string(out)
	if !strings.Contains(got, "app/deletion.go:") || strings.Contains(got, "ignored_test.go") ||
		strings.Count(got, "desktop/nested/wire.go:") != 3 {
		t.Fatalf("unexpected diagnostics:\n%s", got)
	}
}
