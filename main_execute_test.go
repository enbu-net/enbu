package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/enbu-net/enbu/pkg/config"

	"github.com/spf13/cobra"
)

func TestExecuteCommandPreservesError(t *testing.T) {
	t.Parallel()
	want := errors.New("command failure")
	command := &cobra.Command{
		Use: "enbu", SilenceErrors: true, SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if cmd.Context() == nil {
				t.Error("missing command context")
			}
			return want
		},
	}
	command.SetArgs(nil)
	if err := executeCommand(context.Background(), command); !errors.Is(err, want) {
		t.Fatalf("error = %v, want %v", err, want)
	}
}

func TestRepositoryDirIsTheFolderHoldingEnbuToml(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	sub := filepath.Join(root, "a", "b")
	if err := os.MkdirAll(sub, 0o750); err != nil {
		t.Fatal(err)
	}
	if got := repositoryDir(sub); got != sub {
		t.Fatalf("without enbu.toml: %q, want %q", got, sub)
	}
	if err := os.WriteFile(filepath.Join(root, config.FileName), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := repositoryDir(sub); got != root {
		t.Fatalf("below enbu.toml: %q, want %q", got, root)
	}
}

func TestArtifactRepositoryDir(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	nested := filepath.Join(root, "sub")
	if err := os.Mkdir(nested, 0750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, config.ArtifactFileName), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := repositoryDir(nested); got != root {
		t.Fatal(got)
	}
}
