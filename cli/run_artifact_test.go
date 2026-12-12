package cli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/app/apptest"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/environment"
	"github.com/enbu-net/enbu/pkg/runenv"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

func artifactRunInput(id byte, name, data string) app.ArtifactInput {
	return app.ArtifactInput{
		ID: artifact.ID{id}, Source: strings.NewReader(data),
		Metadata: artifact.Metadata{Name: name, Mode: artifact.Opaque, Tags: []string{}, Annotations: map[string]string{}},
	}
}

func artifactRunProject(t *testing.T, inputs ...app.ArtifactInput) (*app.App, app.ArtifactLocation, app.ArtifactApplyResult) {
	t.Helper()
	a := &app.App{RepositoryDir: t.TempDir(), DataDir: t.TempDir(), Identities: &apptest.Identities{}, Storage: storagetest.NewMemory()}
	if _, _, err := run(t, a, "", "artifact", "init", "s3://run-tests"); err != nil {
		t.Fatal(err)
	}
	loc, err := a.ArtifactLocation()
	if err != nil {
		t.Fatal(err)
	}
	result, err := a.ArtifactApply(t.Context(), loc, inputs)
	if err != nil {
		t.Fatal(err)
	}
	return a, loc, result
}

func TestArtifactRunReadsVerifiedViewAndRemembersOnlyOrdinaryNames(t *testing.T) {
	t.Parallel()
	a, _, _ := artifactRunProject(t, artifactRunInput(1, ".env", "KEY=shared-value\nNODE_OPTIONS=loader-value\n"))
	file := filepath.Join(a.RepositoryDir, ".env")
	const local = "KEY=local-value\n"
	if err := os.WriteFile(file, []byte(local), 0o600); err != nil {
		t.Fatal(err)
	}
	env := testEnv("ENBU_TEST_HELPER=1", "ENBU_TEST_PRINT=KEY,NODE_OPTIONS", "KEY=", "NODE_OPTIONS=")
	out, warning := runHelper(t, a, env, nil)
	if out != "KEY=\nNODE_OPTIONS=\n" || !strings.Contains(warning, "not let them pass") {
		t.Fatal(out, warning)
	}
	out, _ = runHelper(t, a, env, nil, "--allow", "key", "--allow", "NODE_OPTIONS")
	if out != "KEY=shared-value\nNODE_OPTIONS=loader-value\n" {
		t.Fatal(out)
	}
	out, warning = runHelper(t, a, env, nil)
	if out != "KEY=shared-value\nNODE_OPTIONS=\n" || !strings.Contains(warning, "change what programs load") {
		t.Fatal(out, warning)
	}
	cmd := New("test", a, Process{Environ: env})
	var masked bytes.Buffer
	cmd.SetOut(&masked)
	cmd.SetErr(new(bytes.Buffer))
	cmd.SetArgs(append([]string{"run", "--"}, helperCommand()...))
	if err := cmd.ExecuteContext(t.Context()); err != nil || masked.String() != "KEY="+runenv.Concealed+"\nNODE_OPTIONS=\n" {
		t.Fatal(masked.String(), err)
	}
	if got, err := os.ReadFile(file); err != nil || string(got) != local {
		t.Fatal("run changed the working copy", err)
	}
}

func TestArtifactRunApprovalsDoNotFollowAReusedPath(t *testing.T) {
	t.Parallel()
	a, loc, result := artifactRunProject(t, artifactRunInput(1, "config/custom", "KEY=first\n"))
	file := filepath.Join(a.RepositoryDir, "config", "custom")
	env := testEnv("ENBU_TEST_HELPER=1", "ENBU_TEST_PRINT=KEY", "KEY=")
	yes := "y\n"
	if out, _ := runHelper(t, a, env, &yes, "--file", file); out != "KEY=first\n" {
		t.Fatal(out)
	}
	old := artifact.Version{Artifact: artifact.ID{1}}
	if err := parseArtifactHex(old.Commit[:], result.Commit); err != nil {
		t.Fatal(err)
	}
	if _, err := a.ArtifactApply(t.Context(), loc, []app.ArtifactInput{
		{ID: old.Artifact, Observed: []artifact.Version{old}},
		artifactRunInput(2, "config/custom", "KEY=second\n"),
	}); err != nil {
		t.Fatal(err)
	}
	if out, warning := runHelper(t, a, env, nil, "--file", file); out != "KEY=\n" || !strings.Contains(warning, "not let them pass") {
		t.Fatal(out, warning)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("run created the file", err)
	}
}

func TestArtifactRunRefusesAmbiguousInvalidOrOversizedViews(t *testing.T) {
	t.Parallel()
	a, _, _ := artifactRunProject(t,
		artifactRunInput(1, ".env", "KEY=first\n"),
		artifactRunInput(2, ".env", "KEY=second\n"),
		artifactRunInput(3, "malformed", "not an assignment\n"),
		artifactRunInput(4, "oversize", "KEY="+strings.Repeat("x", environment.MaxFileBytes)),
	)
	for _, tc := range []struct {
		name string
		want func(error) bool
	}{
		{".env", func(err error) bool { return errors.Is(err, artifact.ErrConflict) }},
		{"malformed", func(err error) bool { return apperr.Is(err, apperr.CodeOutputUnreadable) }},
		{"oversize", func(err error) bool { return apperr.Is(err, apperr.CodeFileTooLarge) }},
	} {
		out, _, err := run(t, a, "", "run", "--file", tc.name, "--", "must-not-start")
		if !tc.want(err) || out != "" {
			t.Errorf("%s: output %q, error %v", tc.name, out, err)
		}
	}
}
