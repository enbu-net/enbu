//go:build linux

package cli

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/fsutil"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
	"github.com/opencontainers/go-digest"
	"github.com/spf13/cobra"
)

const pullPinOther = "other.env"
const pullPinOld = "SECOND=old\n"
const pullPinNewFirst = "FIRST=pull-pin-private-first\n"
const pullPinPrivate = "pull-pin-private-"
const pullPinCode = "artifact_tracking_unsaved"
const pullPinMessage = "The file was saved locally, but enbu could not save its tracking state. Fix the local write issue, then retry the same operation before pushing changes."

func TestPullReportsUnsavedTrackingAfterRename(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("requires enforced write permissions")
	}
	for _, tc := range []struct {
		name             string
		haveEarlierWrite bool
		jsonMode         bool
	}{
		{"default-after-another-file", true, false},
		{"json-after-another-file", true, true},
		{"default-on-first-file", false, false},
		{"json-on-first-file", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newPullPinFixture(t, tc.haveEarlierWrite)
			checkFailedTracking(t, f, tc.haveEarlierWrite, tc.jsonMode)
			f.assertState(t, pullPinOther, "changed")
			if tc.haveEarlierWrite {
				f.assertState(t, ".env", "unchanged")
				executeJSON(t, f.command(), "pull", "--json")
				f.assertState(t, pullPinOther, "unchanged")
				f.assertContent(t, pullPinOther, f.second)
			} else {
				f.assertEditingAfterFailureIsSafe(t)
			}
		})
	}
}

func TestPullInstallFailureIsNotUnsavedTracking(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("requires enforced write permissions")
	}
	f := newPullPinFixture(t, false)
	restoreMode := readOnlyPullDirectory(t, f.app.RepositoryDir)
	response, err := executeJSONResult(t, f.command(), "pull", "--json")
	restoreMode()
	if !errors.Is(err, fs.ErrPermission) || apperr.CodeOf(err) != apperr.CodeInternal ||
		response["ok"] != false || response["data"] != nil {
		t.Fatal("pre-rename failure must stay a generic failure", response, err)
	}
	f.assertContent(t, pullPinOther, pullPinOld)
}

type pullPinFixture struct {
	app    *app.App
	loc    app.ArtifactLocation
	pinDir string
	second string
}

func newPullPinFixture(t *testing.T, two bool) *pullPinFixture {
	t.Helper()
	// Larger than the merge base limit: its chunks are read only for the
	// final staged write, not for caching a merge base.
	second := "SECOND=" + strings.Repeat(pullPinPrivate, artifact.MaxMergeBytes/len(pullPinPrivate)+1) + "\n"
	initial := []app.ArtifactInput{artifactRunInput(2, pullPinOther, pullPinOld)}
	update := []app.ArtifactInput{artifactRunInput(2, pullPinOther, second)}
	if two {
		initial = append(initial, artifactRunInput(1, ".env", "FIRST=old\n"))
		update = append(update, artifactRunInput(1, ".env", pullPinNewFirst))
	}
	a, loc, original := artifactRunProject(t, initial...)
	f := &pullPinFixture{app: a, loc: loc, second: second,
		pinDir: filepath.Join(a.DataDir, "artifacts", loc.Workspace, loc.Genesis, loc.Scope)}
	executeJSON(t, f.command(), "pull", "--yes", "--json")
	var base artifact.Digest
	if err := parseArtifactHex(base[:], original.Commit); err != nil {
		t.Fatal(err)
	}
	for i := range update {
		update[i].Observed = []artifact.Version{{Artifact: update[i].ID, Commit: base}}
	}
	if _, err := a.ArtifactApply(t.Context(), loc, update); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *pullPinFixture) blockPinWriteDuringDownload(t *testing.T, two bool) func() {
	t.Helper()
	remote := f.app.Storage
	var restore func()
	f.app.Storage = storagetest.Wrap(remote, storagetest.Hooks{FetchHead: func(ctx context.Context, store storage.Store, kind storage.Kind, rev digest.Digest) ([]byte, error) {
		if kind == storage.ArtifactChunk && restore == nil {
			if two {
				f.assertContent(t, ".env", pullPinNewFirst)
			}
			restore = readOnlyPullDirectory(t, f.pinDir)
		}
		return store.FetchHead(ctx, kind, rev)
	}})
	return func() {
		f.app.Storage = remote
		if restore == nil {
			t.Fatal("second file was never downloaded")
		}
		restore()
	}
}

func readOnlyPullDirectory(t *testing.T, dir string) func() {
	t.Helper()
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0500); err != nil {
		t.Fatal(err)
	}
	restore := func() {
		if err := os.Chmod(dir, info.Mode().Perm()); err != nil {
			t.Error(err)
		}
	}
	t.Cleanup(restore)
	return restore
}

func checkFailedTracking(t *testing.T, f *pullPinFixture, two, jsonMode bool) {
	t.Helper()
	restore := f.blockPinWriteDuringDownload(t, two)
	cmd := f.command()
	var stdout, stderr bytes.Buffer
	args := []string{"pull"}
	if jsonMode {
		args = append(args, "--json")
	}
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs(args)
	err := cmd.ExecuteContext(t.Context())
	RenderExecutionError(cmd, err, args, false)
	restore()
	var path *os.PathError
	if !errors.Is(err, fs.ErrPermission) || !errors.As(err, &path) || apperr.ExitCode(err) != 1 ||
		filepath.Dir(path.Path) != f.pinDir || !strings.HasPrefix(filepath.Base(path.Path), fsutil.TempPrefix) {
		t.Fatal("the original local pin-write failure was not preserved", err)
	}
	f.assertContent(t, pullPinOther, f.second)
	f.checkRenderedTrackingError(t, stdout.String(), stderr.String(), two, jsonMode)
}

func (f *pullPinFixture) checkRenderedTrackingError(t *testing.T, stdout, stderr string, two, jsonMode bool) {
	t.Helper()
	for _, private := range []string{f.app.DataDir, f.app.RepositoryDir, f.loc.Storage, f.loc.Genesis, pullPinPrivate} {
		if strings.Contains(stdout+stderr, private) {
			t.Fatal("a private value or path appeared in the output")
		}
	}
	switch {
	case jsonMode && stderr != "":
		t.Fatal("JSON mode emitted stderr", stderr)
	case !jsonMode && stderr != "Error: "+pullPinMessage+"\n":
		t.Fatal("missing actionable terminal error", stderr)
	}
	if two || jsonMode {
		result := assertOneJSONObject(t, stdout)
		payload := objectField(t, result, "error")
		if result["ok"] != false || payload["code"] != pullPinCode || payload["message"] != pullPinMessage ||
			len(objectField(t, payload, "params")) != 0 {
			t.Fatal("expected sanitized tracking failure", result)
		}
		if two {
			if !reflect.DeepEqual(objectField(t, result, "data")["written"], []any{".env"}) {
				t.Fatal("only the earlier, recorded file should be in written", result)
			}
		} else if result["data"] != nil {
			t.Fatal("no file was recorded", result)
		}
	} else if stdout != "" {
		t.Fatal("no recorded file should appear on stdout", stdout)
	}
}

func (f *pullPinFixture) assertEditingAfterFailureIsSafe(t *testing.T) {
	t.Helper()
	const edited = "SECOND=locally-edited-during-recovery\n"
	path := filepath.Join(f.app.RepositoryDir, pullPinOther)
	if err := os.WriteFile(path, []byte(edited), 0600); err != nil {
		t.Fatal(err)
	}
	response, err := executeJSONResult(t, f.command(), "pull", "--json")
	if err == nil || apperr.CodeOf(err) == apperr.Code(pullPinCode) || response["ok"] != false || response["data"] != nil {
		t.Fatal("retry must reject a now-dirty working copy before renaming", response, err)
	}
	f.assertContent(t, pullPinOther, edited)
}

func (f *pullPinFixture) assertContent(t *testing.T, path, contents string) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(f.app.RepositoryDir, path))
	if err != nil || string(raw) != contents {
		t.Fatal("unexpected file contents", err)
	}
}

func (f *pullPinFixture) assertState(t *testing.T, path, state string) {
	t.Helper()
	view, err := f.app.ArtifactQuery(t.Context(), f.loc)
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range view.Files {
		if file.Path == path {
			if file.State != state {
				t.Fatalf("status of %s: got %s, want %s", path, file.State, state)
			}
			return
		}
	}
	t.Fatal("tracked path disappeared", path)
}

func (f *pullPinFixture) command() *cobra.Command {
	return New("test", f.app, Process{Dir: f.app.RepositoryDir})
}
