package cli

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
)

func TestStorageMigrateRequiresPausedWrites(t *testing.T) {
	t.Parallel()
	a, _ := newSeededApp(t, map[string]string{"KEY": "secret"})
	cmd := NewWithApp("test", a)
	cmd.SetArgs([]string{"storage", "migrate", "s3://bucket/team"})
	if err := cmd.Execute(); !apperr.Is(err, apperr.CodeInvalidArgument) {
		t.Fatalf("got %v", err)
	}
}
func TestStorageMigrateCopiesAndPersistsDestination(t *testing.T) {
	t.Parallel()
	a, _ := newSeededApp(t, map[string]string{"KEY": "secret"})
	url := "local:///" + strings.TrimPrefix(filepath.ToSlash(t.TempDir()), "/")
	cmd := NewWithApp("test", a)
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"storage", "migrate", url, "--writes-paused", "--json"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadProjectFrom(a.RepositoryDir)
	if err != nil || cfg.Storage != url {
		t.Fatalf("config %+v %v", cfg, err)
	}
	if !strings.Contains(out.String(), `"ok":true`) {
		t.Fatalf("output %s", out.String())
	}
}

func TestStorageUsageAndRefound(t *testing.T) {
	t.Parallel()
	a, _ := newSeededApp(t, map[string]string{"KEY": "secret"})
	cmd := NewWithApp("test", a)
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"storage", "usage", "--json"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"max_controls":10000`) || !strings.Contains(out.String(), `"near_limit":false`) {
		t.Fatalf("output %s", out.String())
	}
	// A device whose storage is handed in cannot move.
	cmd = NewWithApp("test", a)
	cmd.SetArgs([]string{"storage", "refound"})
	if err := cmd.Execute(); !apperr.Is(err, apperr.CodeInvalidArgument) {
		t.Fatalf("got %v", err)
	}
}
