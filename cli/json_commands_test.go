package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/app/apptest"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
	gitprovider "github.com/enbu-net/enbu/pkg/provider/git"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

func TestJSONSecretCommands(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		command string
		initial map[string]string
		here    string // the .env in the folder
		args    []string
		secrets []string
	}{
		{name: "add", command: "add", here: "API_KEY=secret\n", args: []string{".env"}, secrets: []string{"secret"}},
		{name: "push", command: "push", initial: map[string]string{"API_KEY": "old"}, here: "API_KEY=new\n", args: []string{"--yes"}, secrets: []string{"old", "new"}},
		{name: "rm", command: "rm", initial: map[string]string{"API_KEY": "secret"}, args: []string{".env"}, secrets: []string{"secret"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			a, _ := newSeededApp(t, tt.initial)
			a.DataDir = t.TempDir()
			if tt.initial != nil {
				if _, err := a.PullToFolder(context.Background(), "default", app.PullOptions{ConfirmAll: true}); err != nil {
					t.Fatal(err)
				}
			}
			if tt.here != "" {
				if err := os.WriteFile(filepath.Join(a.RepositoryDir, ".env"), []byte(tt.here), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			commandArgs := []string{tt.command, "--json"}
			for _, arg := range tt.args {
				// Paths are relative to the working directory, which a
				// parallel test leaves alone.
				if arg == ".env" {
					arg = filepath.Join(a.RepositoryDir, arg)
				}
				commandArgs = append(commandArgs, arg)
			}
			envelope := executeJSON(t, NewWithApp("test", a), commandArgs...)
			data := objectField(t, envelope, "data")
			if got := stringField(t, data, "action"); got != tt.command {
				t.Fatalf("action = %q, want %q", got, tt.command)
			}
			if got := stringField(t, data, "environment"); got != app.DefaultEnvironment {
				t.Fatalf("environment = %q", got)
			}
			serialized := fmt.Sprint(envelope)
			for _, secret := range tt.secrets {
				if strings.Contains(serialized, secret) {
					t.Fatalf("secret value %q leaked in response: %#v", secret, envelope)
				}
			}
		})
	}
}

// pull --json saves the files like pull and reports their paths, never the
// values, so the response can go to a log.
func TestJSONPullSavesFilesAndPrintsNoValues(t *testing.T) {
	t.Parallel()
	a, _ := newSeededApp(t, map[string]string{
		"API_KEY":   "secret-value",
		"MULTILINE": "first\nsecond",
	})

	envelope := executeJSON(t, NewWithApp("test", a), "pull", "--json")
	if strings.Contains(fmt.Sprint(envelope), "secret-value") {
		t.Fatalf("pull --json printed a value: %v", envelope)
	}
	data := objectField(t, envelope, "data")
	if pending, _ := data["pending"].([]any); len(pending) != 1 || pending[0] != ".env" {
		t.Fatalf("pending = %v, want the new path .env", data["pending"])
	}
	if _, err := os.Stat(filepath.Join(a.RepositoryDir, ".env")); !os.IsNotExist(err) {
		t.Fatalf("pull --json saved a new path without --yes: %v", err)
	}

	envelope = executeJSON(t, NewWithApp("test", a), "pull", "--json", "--yes")
	if written, _ := objectField(t, envelope, "data")["written"].([]any); len(written) != 1 {
		t.Fatalf("written = %v", written)
	}
	if b, err := os.ReadFile(filepath.Join(a.RepositoryDir, ".env")); err != nil || !strings.Contains(string(b), "secret-value") {
		t.Fatalf(".env = %q, %v", b, err)
	}
}

func TestJSONSwitchOperations(t *testing.T) {
	t.Parallel()
	a := switchApp(t)

	create := executeJSON(t, NewWithApp("test", a), "switch", "--create", "staging", "--json")
	if got := stringField(t, objectField(t, create, "data"), "action"); got != "create" {
		t.Fatalf("create action = %q", got)
	}

	list := executeJSON(t, NewWithApp("test", a), "switch", "--list", "--json")
	data := objectField(t, list, "data")
	environments, ok := data["environments"].([]any)
	if !ok || len(environments) != 2 {
		t.Fatalf("environments = %#v", data["environments"])
	}

	switched := executeJSON(t, NewWithApp("test", a), "switch", "default", "--json")
	if got := stringField(t, objectField(t, switched, "data"), "action"); got != "switch" {
		t.Fatalf("switch action = %q", got)
	}

	renamed := executeJSON(t, NewWithApp("test", a), "switch", "--move", "staging", "stage", "--json")
	if got := stringField(t, objectField(t, renamed, "data"), "action"); got != "rename" {
		t.Fatalf("rename action = %q", got)
	}

	deleted := executeJSON(t, NewWithApp("test", a), "switch", "--delete", "stage", "--json")
	if got := stringField(t, objectField(t, deleted, "data"), "action"); got != "delete" {
		t.Fatalf("delete action = %q", got)
	}
}

func TestJSONHistoryCommands(t *testing.T) {
	t.Parallel()
	tempRepository(t)
	a, _ := newSeededApp(t, nil)
	ctx := context.Background()
	// Each change leaves a signed history snapshot.
	for _, step := range []func() error{
		func() error { return a.AddVariable(ctx, app.Env("default"), "", "A", "1") },
		func() error { return a.EditVariable(ctx, app.Env("default"), "", "A", "2") },
		func() error { return a.AddVariable(ctx, app.Env("default"), "", "B", "3") },
	} {
		if err := step(); err != nil {
			t.Fatal(err)
		}
	}

	list := executeJSON(t, NewWithApp("test", a), "history", "list", "--json")
	entries, ok := objectField(t, list, "data")["entries"].([]any)
	if !ok || len(entries) != 3 {
		t.Fatalf("entries = %#v", objectField(t, list, "data")["entries"])
	}

	diff := executeJSON(t, NewWithApp("test", a), "history", "diff", "2", "3", "--json")
	diffData := objectField(t, diff, "data")
	added, ok := diffData["added"].([]any)
	if !ok || len(added) != 1 || added[0] != "B" {
		t.Fatalf("added = %#v", diffData["added"])
	}

	restore := executeJSON(t, NewWithApp("test", a), "history", "restore", "1", "--json")
	if got := objectField(t, restore, "data")["version"]; got != float64(1) {
		t.Fatalf("version = %#v", got)
	}
	if got := secretsOf(t, a); !reflect.DeepEqual(got, map[string]string{"A": "1"}) {
		t.Fatalf("restored secrets = %v", got)
	}

	if _, err := executeJSONResult(t, NewWithApp("test", a), "history", "compact", "--json"); !apperr.Is(err, apperr.CodeInvalidArgument) {
		t.Fatalf("compact without --keep: %v", err)
	}
	compact := executeJSON(t, NewWithApp("test", a), "history", "compact", "--keep", "1", "--json")
	compactData := objectField(t, compact, "data")
	if compactData["kept"] != float64(1) || compactData["removed"] == float64(0) {
		t.Fatalf("compact = %#v", compactData)
	}
	list = executeJSON(t, NewWithApp("test", a), "history", "list", "--json")
	if entries, _ := objectField(t, list, "data")["entries"].([]any); len(entries) != 1 {
		t.Fatalf("entries after compaction = %#v", objectField(t, list, "data")["entries"])
	}
	if got := secretsOf(t, a); !reflect.DeepEqual(got, map[string]string{"A": "1"}) {
		t.Fatalf("secrets after compaction = %v", got)
	}
}

func TestJSONInit(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	store := storagetest.NewMemory()
	a := &app.App{DataDir: t.TempDir(),
		Storage:       store,
		TokenProvider: &deleteTestTokenProvider{},
		RepoDetector:  &deleteTestRepoDetector{},
		Identities:    &apptest.Identities{},
		Git:           &jsonInitGit{root: dir},
		RepositoryDir: dir,
	}
	envelope := executeJSON(t, NewWithApp("test", a), "init", "--json")
	data := objectField(t, envelope, "data")
	if got := stringField(t, data, "mode"); got != "initialize" {
		t.Fatalf("mode = %q", got)
	}
	if stringField(t, data, "public_key") == "" || stringField(t, data, "device_id") == "" || stringField(t, data, "fingerprint") == "" {
		t.Fatalf("missing key material in %v", data)
	}
	if data["pending"] != false {
		t.Fatalf("the founder must not be pending: %v", data["pending"])
	}
	// The workspace is rooted in a signed Control.
	if controls, err := store.Discover(context.Background(), storage.KindControl, ""); err != nil || len(controls) != 1 {
		t.Fatalf("controls: %v %v", controls, err)
	}
	content, err := os.ReadFile(filepath.Join(dir, "enbu.toml"))
	if err != nil || !strings.Contains(string(content), "control_genesis") {
		t.Fatalf("enbu.toml lacks the trusted genesis: %s %v", content, err)
	}
}

func TestJSONInitJoinWithoutIdentityUpdatesGitignore(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	// Another device already created the workspace and stored a secret. Its
	// enbu.toml, with the trusted genesis, is what the repository shares.
	store := storagetest.NewMemory()
	founder := &app.App{DataDir: t.TempDir(), TokenProvider: &deleteTestTokenProvider{}, RepoDetector: &deleteTestRepoDetector{}, Identities: &apptest.Identities{}, RepositoryDir: t.TempDir()}
	bootstrapCLIApp(t, founder, store)
	if err := founder.AddVariable(context.Background(), app.Env("default"), "", "KEY", "value"); err != nil {
		t.Fatal(err)
	}
	shared, err := os.ReadFile(filepath.Join(founder.RepositoryDir, "enbu.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "enbu.toml"), shared, 0o644); err != nil {
		t.Fatal(err)
	}

	a := &app.App{
		Storage:       store,
		TokenProvider: &deleteTestTokenProvider{},
		RepoDetector:  &deleteTestRepoDetector{},
		Identities:    &apptest.Identities{},
		Git:           &jsonInitGit{root: dir},
		DataDir:       t.TempDir(),
	}
	a.RepositoryDir = dir
	envelope := executeJSON(t, NewWithApp("test", a), "init", "--json")
	data := objectField(t, envelope, "data")
	if got := stringField(t, data, "mode"); got != "join" {
		t.Fatalf("mode = %q", got)
	}
	if data["pending"] != true {
		t.Fatalf("a new device must wait for approval: %v", data["pending"])
	}

	content, err := os.ReadFile(filepath.Join(dir, ".gitignore"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(content), ".env") {
		t.Fatalf(".gitignore does not contain .env: %q", content)
	}
}

func tempRepository(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	content := `version = "v1alpha3"
default_env = "default"

[env.default]
output = ".env"
`
	if err := os.WriteFile(filepath.Join(dir, "enbu.toml"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

type jsonInitGit struct {
	root string
}

func (g *jsonInitGit) Inspect(context.Context, string) (gitprovider.Repository, error) {
	return gitprovider.Repository{Root: g.root, HasGit: true}, nil
}

// A device that trusts one genesis refuses an enbu.toml naming another until
// init runs with --accept-new-genesis, which reports what it replaced.
func TestJSONInitAcceptNewGenesis(t *testing.T) {
	t.Parallel()
	dir := tempRepository(t)
	store := storagetest.NewMemory()
	founder := &app.App{DataDir: t.TempDir(), TokenProvider: &deleteTestTokenProvider{}, RepoDetector: &deleteTestRepoDetector{}, Identities: &apptest.Identities{}, RepositoryDir: t.TempDir()}
	bootstrapCLIApp(t, founder, store)
	trusted, err := config.LoadProjectFrom(founder.RepositoryDir)
	if err != nil {
		t.Fatal(err)
	}
	// Someone who can write to storage founds a second Control for the workspace.
	rivalDir := t.TempDir()
	rival := *trusted
	rival.ControlGenesis = ""
	if err := config.SaveProjectTo(rivalDir, &rival); err != nil {
		t.Fatal(err)
	}
	if err := apptest.Control(context.Background(), store, rivalDir, &apptest.Identities{}); err != nil {
		t.Fatal(err)
	}
	rivalCfg, err := config.LoadProjectFrom(rivalDir)
	if err != nil {
		t.Fatal(err)
	}

	newApp := func() *app.App {
		return &app.App{DataDir: t.TempDir(), Storage: store, TokenProvider: &deleteTestTokenProvider{}, RepoDetector: &deleteTestRepoDetector{},
			Identities: &apptest.Identities{}, Git: &jsonInitGit{root: dir}, RepositoryDir: dir}
	}
	checkpoints := t.TempDir()
	run := func(args ...string) (map[string]any, error) {
		a := newApp()
		a.DataDir = checkpoints
		return executeJSONResult(t, NewWithApp("test", a), args...)
	}
	if err := config.SaveProjectTo(dir, trusted); err != nil {
		t.Fatal(err)
	}
	if _, err := run("init", "--json"); err != nil {
		t.Fatal(err)
	}
	if err := config.SaveProjectTo(dir, rivalCfg); err != nil {
		t.Fatal(err)
	}
	envelope, err := run("init", "--json")
	if err == nil {
		t.Fatal("init accepted a different genesis")
	}
	if code := stringField(t, objectField(t, envelope, "error"), "code"); code != "trust_root_changed" {
		t.Fatalf("code = %q", code)
	}
	envelope, err = run("init", "--accept-new-genesis", "--json")
	if err != nil {
		t.Fatal(err)
	}
	data := objectField(t, envelope, "data")
	if got := stringField(t, data, "replaced_genesis"); got != trusted.ControlGenesis {
		t.Fatalf("replaced_genesis = %q, want %q", got, trusted.ControlGenesis)
	}
	if got := stringField(t, data, "control_genesis"); got != rivalCfg.ControlGenesis {
		t.Fatalf("control_genesis = %q, want %q", got, rivalCfg.ControlGenesis)
	}
}
