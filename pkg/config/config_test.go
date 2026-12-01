package config

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"uuid"
)

func TestNewProjectWorkspaceIDs(t *testing.T) {
	t.Parallel()
	first := NewProject()
	second := NewProject()
	if first.WorkspaceID == second.WorkspaceID {
		t.Fatal("different workspaces share an identity")
	}
	for _, cfg := range []*ProjectConfig{first, second} {
		id, err := uuid.Parse(cfg.WorkspaceID)
		if err != nil {
			t.Fatalf("invalid workspace UUID %q: %v", cfg.WorkspaceID, err)
		}
		if id.String() != cfg.WorkspaceID || id[6]>>4 != 4 || id[8]>>6 != 2 {
			t.Fatalf("workspace ID is not a canonical RFC 9562 UUID v4: %q", cfg.WorkspaceID)
		}
	}
}

func TestParseGitHubRemote(t *testing.T) {
	t.Parallel()
	for _, remote := range []string{
		"git@github.com:enbu-net/enbu.git",
		"git@github.com:enbu-net/enbu",
		"https://github.com/enbu-net/enbu.git",
		"https://github.com/enbu-net/enbu",
		"https://github.com/enbu-net/enbu/",
		"https://user@github.com/enbu-net/enbu.git",
		"ssh://git@github.com/enbu-net/enbu.git",
	} {
		owner, repo, err := ParseGitHubRemote(remote)
		if err != nil || owner != "enbu-net" || repo != "enbu" {
			t.Errorf("%s: got %s/%s %v, want enbu-net/enbu", remote, owner, repo, err)
		}
	}
}

func TestParseGitHubRemoteRejectsOthers(t *testing.T) {
	t.Parallel()
	for _, remote := range []string{
		"not-a-url",
		"git@github.com",
		"git@github.com:enbu-net",
		"https://github.com/enbu-net",
		"https://github.com/enbu-net/enbu/tree/main",
		"https://gitlab.com/enbu-net/enbu.git",
		"git@gitlab.com:enbu-net/enbu.git",
		"https://github.example.com/enbu-net/enbu.git",
		"file:///srv/git/enbu.git",
		"/srv/git/enbu.git",
	} {
		if owner, repo, err := ParseGitHubRemote(remote); err == nil {
			t.Errorf("%s: got %s/%s, want an error", remote, owner, repo)
		}
	}
}

func TestLoadProjectConfig(t *testing.T) {
	dir := t.TempDir()
	origDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(origDir) })
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}

	content := `version = "v1alpha3"` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "enbu.toml"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := LoadProject()
	if err != nil {
		t.Fatalf("LoadProject: %v", err)
	}
	if cfg.Version != "v1alpha3" {
		t.Fatalf("got version %q, want %q", cfg.Version, "v1alpha3")
	}
}

// enbu.toml says only where the workspace is. Environments live in storage,
// so a file from before that lists them loads with none and writes back
// without them.
func TestProjectFileHoldsNoEnvironments(t *testing.T) {
	t.Parallel()
	cfg, err := ParseProject(`version = "v1alpha3"
workspace_id = "0192f3a0-7c1e-4a55-9d3c-000000000000"
default_env = "prod"
storage = "oci://ghcr.io/team/app-enbu"

[env.prod]
output = ".env.production"
`)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Environments) != 0 {
		t.Fatalf("environments read from enbu.toml: %+v", cfg.Environments)
	}
	cfg.Environments = map[string]EnvironmentConfig{"prod": {Incarnation: "x"}}
	data, err := MarshalProject(cfg)
	if err != nil {
		t.Fatal(err)
	}
	want := "version = \"v1alpha3\"\nworkspace_id = \"0192f3a0-7c1e-4a55-9d3c-000000000000\"\nstorage = \"oci://ghcr.io/team/app-enbu\"\n"
	if string(data) != want {
		t.Fatalf("enbu.toml =\n%s\nwant\n%s", data, want)
	}
}

func TestCurrentEnvironmentFallsBackToDefaultThenTheFirst(t *testing.T) {
	t.Parallel()
	cfg := &ProjectConfig{Environments: map[string]EnvironmentConfig{"prod": {}, "dev": {}}}
	if got := cfg.CurrentEnvironment(); got != "dev" {
		t.Fatalf("without default: %q", got)
	}
	cfg.Environments["default"] = EnvironmentConfig{}
	if got := cfg.CurrentEnvironment(); got != "default" {
		t.Fatalf("with default: %q", got)
	}
	cfg.Current = "prod"
	if got := cfg.CurrentEnvironment(); got != "prod" {
		t.Fatalf("chosen: %q", got)
	}
	cfg.Current = "gone"
	if got := cfg.CurrentEnvironment(); got != "default" {
		t.Fatalf("stale choice: %q", got)
	}
	if got := cfg.Resource("prod"); got != "secrets/prod" {
		t.Fatalf("unnamed resource: %q", got)
	}
	cfg.Environments["prod"] = EnvironmentConfig{Incarnation: "abc"}
	if got := cfg.Resource("prod"); got != "secrets/abc" {
		t.Fatalf("named resource: %q", got)
	}
}

func TestLoadProjectConfigNotFound(t *testing.T) {
	dir := t.TempDir()
	origDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(origDir) })
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}

	_, err = LoadProject()
	if err == nil {
		t.Fatal("expected error when enbu.toml not found")
	}
}

func TestLoadProjectUnsupportedVersion(t *testing.T) {
	versions := []string{"", "0.1", "v2", "1.0"}
	for _, v := range versions {
		t.Run(v, func(t *testing.T) {
			dir := t.TempDir()
			origDir, err := os.Getwd()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chdir(origDir) })
			if err := os.Chdir(dir); err != nil {
				t.Fatal(err)
			}
			content := fmt.Sprintf("version = %q\n", v)
			if err := os.WriteFile(filepath.Join(dir, "enbu.toml"), []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
			_, err = LoadProject()
			if err == nil {
				t.Fatalf("expected error for version %q", v)
			}
		})
	}
}

func TestSaveProject(t *testing.T) {
	dir := t.TempDir()
	origDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(origDir) })
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}

	cfg := NewProject()
	if err := SaveProjectTo("", cfg); err != nil {
		t.Fatalf("SaveProjectTo: %v", err)
	}

	loaded, err := LoadProject()
	if err != nil {
		t.Fatalf("LoadProject after save: %v", err)
	}
	if loaded.Version != "v1alpha3" {
		t.Fatalf("got version %q, want %q", loaded.Version, "v1alpha3")
	}
	if loaded.WorkspaceID != cfg.WorkspaceID {
		t.Fatalf("got workspace %q, want %q", loaded.WorkspaceID, cfg.WorkspaceID)
	}
}

func TestValidEnvironmentName(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		want bool
	}{
		{"default", true},
		{"dev", true},
		{"stage-1", true},
		{"prod.us", true},
		{"", false},
		{"prod/us", false},
		{"prod us", false},
	}
	for _, tt := range tests {
		if got := ValidEnvironmentName(tt.name); got != tt.want {
			t.Errorf("ValidEnvironmentName(%q) = %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestLocalState_RoundTrip(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())

	want := &LocalConfig{Previous: "dev"}
	if err := SaveLocalStateTo(DataDir(), "myorg/myrepo", want); err != nil {
		t.Fatalf("SaveLocalState: %v", err)
	}

	got, err := LoadLocalStateFrom(DataDir(), "myorg/myrepo")
	if err != nil {
		t.Fatalf("LoadLocalState: %v", err)
	}
	if got.Previous != want.Previous {
		t.Errorf("Previous = %q, want %q", got.Previous, want.Previous)
	}
	info, err := os.Stat(filepath.Join(DataDir(), "state", uuidOrHash("myorg/myrepo")+".toml"))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("state file mode = %v, want 0600", info.Mode().Perm())
	}
}

func TestLoadLocalState_Missing(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())

	cfg, err := LoadLocalStateFrom(DataDir(), "noorg/norepo")
	if err != nil {
		t.Fatalf("LoadLocalState: %v", err)
	}
	if cfg.Previous != "" {
		t.Errorf("Previous = %q, want empty", cfg.Previous)
	}
}

func TestLocalStatePath(t *testing.T) {
	t.Parallel()
	data := t.TempDir()
	path := LocalStatePath(data, "MyOrg/MyRepo")
	want := filepath.Join(data, "state", uuidOrHash("MyOrg/MyRepo")+".toml")
	if path != want {
		t.Errorf("LocalStatePath = %q, want %q", path, want)
	}
}

func TestControlGenesisSurvivesSaveAndLoad(t *testing.T) {
	t.Parallel()
	cfg := NewProject()
	cfg.ControlGenesis = "sha256:" + strings.Repeat("a", 64)
	dir := t.TempDir()
	if err := SaveProjectTo(dir, cfg); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadProjectFrom(dir)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.ControlGenesis != cfg.ControlGenesis || loaded.WorkspaceID != cfg.WorkspaceID {
		t.Fatalf("loaded %+v, want genesis %s", loaded, cfg.ControlGenesis)
	}
}

func TestProjectWithoutControlGenesisOmitsTheKey(t *testing.T) {
	t.Parallel()
	b, err := MarshalProject(NewProject())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "control_genesis") {
		t.Fatalf("empty genesis was written:\n%s", b)
	}
}
