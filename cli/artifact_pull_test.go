package cli

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
	"github.com/opencontainers/go-digest"
)

func TestPullReportsFilesInstalledBeforeFailure(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		args []string
		all  bool
	}{
		{"explicit", []string{"pull", ".env", "other.env", "--json"}, false},
		{"all", []string{"pull", "--yes", "--json"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			testPartialPull(t, tc.args, tc.all)
		})
	}
}

func testPartialPull(t *testing.T, args []string, all bool) {
	t.Helper()
	const first = "TEST=first-private-value\n"
	second := "TEST=" + strings.Repeat("second-private-value", artifact.MaxInlineBytes/16) + "\n"
	a, _, _ := artifactRunProject(t, artifactRunInput(1, ".env", first), artifactRunInput(2, "other.env", second))
	remote := a.Storage
	cause := &net.OpError{Op: "read", Net: "tcp", Err: errors.New("private transport detail")}
	a.Storage = storagetest.Wrap(remote, storagetest.Hooks{FetchHead: func(ctx context.Context, store storage.Store, kind storage.Kind, rev digest.Digest) ([]byte, error) {
		// The first value is inline. Only the second value reads a chunk.
		if kind == storage.ArtifactChunk {
			return nil, cause
		}
		return store.FetchHead(ctx, kind, rev)
	}})
	firstPath := filepath.Join(a.RepositoryDir, ".env")
	secondPath := filepath.Join(a.RepositoryDir, "other.env")
	p := Process{Dir: a.RepositoryDir}
	ok, err := executeJSONResult(t, New("test", a, p), "pull", "other.env", "--json")
	if !errors.Is(err, cause) || ok["data"] != nil {
		t.Fatal("failure before any write reported changes", ok, err)
	}
	response, err := executeJSONResult(t, New("test", a, p), args...)
	checkPartialPullFailure(t, response, err, cause, firstPath, secondPath)
	written := response["data"]
	if all {
		payload := objectField(t, response, "data")
		written = payload["written"]
		if !reflect.DeepEqual(payload["pending"], []any{}) {
			t.Fatal("approved paths still listed as awaiting consent", payload)
		}
	}
	if !reflect.DeepEqual(written, []any{".env"}) {
		t.Fatalf("written = %#v; want only the file saved before failure", written)
	}
	a.Storage = remote
	executeJSON(t, New("test", a, p), args...)
	if data, err := os.ReadFile(secondPath); err != nil || string(data) != second {
		t.Fatal("retry did not restore the second file", err)
	}
}

func checkPartialPullFailure(t *testing.T, response map[string]any, reported, cause error, firstPath, secondPath string) {
	t.Helper()
	if data, err := os.ReadFile(firstPath); err != nil || string(data) != "TEST=first-private-value\n" {
		t.Fatal("the first verified file should already be present", err)
	}
	if _, err := os.Lstat(secondPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the failed file must not be installed", err)
	}
	if !errors.Is(reported, cause) || apperr.ExitCode(reported) != 1 || response["ok"] != false {
		t.Fatal("network failure and exit status must be preserved", response, reported)
	}
	if stringField(t, objectField(t, response, "error"), "code") != string(apperr.CodeNetworkUnreachable) {
		t.Fatal("lost network guidance", response)
	}
	raw, err := json.Marshal(response)
	if err != nil || strings.Contains(string(raw), "private-") || strings.Contains(string(raw), "private transport detail") {
		t.Fatal("private file contents or error cause leaked", err)
	}
}
