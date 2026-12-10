package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/environment"
	"github.com/enbu-net/enbu/pkg/merge"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
	"github.com/opencontainers/go-digest"
)

func envNames(t *testing.T, a *App) []string {
	t.Helper()
	envs, err := a.ListEnvironments(bg)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, len(envs))
	for i, e := range envs {
		names[i] = e.Name
	}
	return names
}

func sameNames(got []string, want ...string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func readEnbuToml(t *testing.T, a *App) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(a.RepositoryDir, "enbu.toml"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// A teammate sees an environment someone else created, renamed or deleted
// without anyone sharing a file: the list lives in storage, and enbu.toml
// never changes.
func TestEnvironmentsLiveInStorage(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	bob := approved(t, alice)
	bob.DataDir = t.TempDir()
	before := readEnbuToml(t, alice)
	if err := alice.CreateEnvironment(bg, "staging"); err != nil {
		t.Fatal(err)
	}
	if err := alice.AddVariable(bg, Env("staging"), "", "TOKEN", "s"); err != nil {
		t.Fatal(err)
	}
	if got := envNames(t, bob); !sameNames(got, "default", "staging") {
		t.Fatalf("bob sees %v", got)
	}
	if err := bob.RenameEnvironment(bg, "staging", "stage"); err != nil {
		t.Fatal(err)
	}
	if got := envNames(t, alice); !sameNames(got, "default", "stage") {
		t.Fatalf("alice sees %v after bob's rename", got)
	}
	// alice was in staging; her choice follows only her own rename, so she is
	// back in the default.
	if current, err := alice.CurrentEnvironment(bg); err != nil || current != "default" {
		t.Fatalf("alice's current = %q, %v", current, err)
	}
	got, err := alice.ListVariables(bg, "stage", "")
	if err != nil || len(got) != 1 || got["TOKEN"] != "s" {
		t.Fatalf("secrets after rename = %v, %v", got, err)
	}
	if _, err := bob.DeleteEnvironment(bg, "stage", false); err != nil {
		t.Fatal(err)
	}
	if got := envNames(t, alice); !sameNames(got, "default") {
		t.Fatalf("alice sees %v after bob's delete", got)
	}
	if after := readEnbuToml(t, alice); after != before {
		t.Fatalf("enbu.toml changed:\n%s", after)
	}
}

// Renaming keeps the storage lineage, so the history stays.
func TestRenameKeepsHistory(t *testing.T) {
	t.Parallel()
	a := newAlice(t)
	if err := a.CreateEnvironment(bg, "staging"); err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"1", "2"} {
		if err := a.AddVariable(bg, Env("staging"), "", "K"+v, v); err != nil {
			t.Fatal(err)
		}
	}
	resource := resourceOf(t, a, "staging")
	if err := a.RenameEnvironment(bg, "staging", "STAGING"); err != nil {
		t.Fatal(err)
	}
	if got := resourceOf(t, a, "STAGING"); got != resource {
		t.Fatalf("rename moved %s to %s", resource, got)
	}
	history, err := a.ListHistory(bg, "STAGING")
	if err != nil || len(history) < 3 {
		t.Fatalf("history after rename = %v, %v", history, err)
	}
	if current, _ := a.CurrentEnvironment(bg); current != "STAGING" {
		t.Fatalf("current after rename = %q", current)
	}
	for _, args := range [][2]string{{"STAGING", "Default"}, {"STAGING", "STAGING"}} {
		if err := a.RenameEnvironment(bg, args[0], args[1]); !apperr.Is(err, apperr.CodeEnvironmentExists) {
			t.Fatalf("rename %v: %v", args, err)
		}
	}
}

// Deleting keeps the secrets in storage, so a mistake loses nothing, and a new
// environment of the same name starts empty.
func TestDeleteKeepsRevisionsUntilPurged(t *testing.T) {
	t.Parallel()
	a := newAlice(t)
	if err := a.CreateEnvironment(bg, "staging"); err != nil {
		t.Fatal(err)
	}
	if err := a.AddVariable(bg, Env("staging"), "", "TOKEN", "kept"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.DeleteEnvironment(bg, "staging", false); !apperr.Is(err, apperr.CodeInvalidArgument) {
		t.Fatalf("deleting the current environment: %v", err)
	}
	if err := a.SwitchEnvironment(bg, "default"); err != nil {
		t.Fatal(err)
	}
	old := resourceOf(t, a, "staging")
	deleted, err := a.DeleteEnvironment(bg, "staging", false)
	if err != nil || environment.ResourcePrefix+deleted.Incarnation != old {
		t.Fatalf("delete = %+v, %v", deleted, err)
	}
	if got := envNames(t, a); !sameNames(got, "default") {
		t.Fatalf("deleted environment listed: %v", got)
	}
	ws := mustWorkspace(t, a)
	if revs, err := a.Storage.Discover(bg, storage.KindState, storage.StateScope(ws, old)); err != nil || len(revs) == 0 {
		t.Fatalf("delete removed the revisions: %v %v", revs, err)
	}
	if err := a.CreateEnvironment(bg, "staging"); err != nil {
		t.Fatal(err)
	}
	if resourceOf(t, a, "staging") == old {
		t.Fatal("a re-created environment reused the deleted one's storage")
	}
	if got, err := a.ListVariables(bg, "staging", ""); err != nil || len(got) != 0 {
		t.Fatalf("re-created environment = %v, %v", got, err)
	}
	if _, err := a.PurgeIncarnation(bg, deleted.Incarnation); err != nil {
		t.Fatal(err)
	}
	if revs, _ := a.Storage.Discover(bg, storage.KindState, storage.StateScope(ws, old)); len(revs) != 1 {
		t.Fatalf("purge left %d revisions, want the one marking it deleted", len(revs))
	}
}

// What a person sees of an environment never includes enbu's own keys.
func TestEnvironmentNameIsNotASecret(t *testing.T) {
	t.Parallel()
	a := newAlice(t)
	if err := a.CreateEnvironment(bg, "staging"); err != nil {
		t.Fatal(err)
	}
	if err := a.AddVariable(bg, Env("staging"), "", "TOKEN", "v"); err != nil {
		t.Fatal(err)
	}
	got, err := a.ListVariables(bg, "staging", "")
	if err != nil || len(got) != 1 {
		t.Fatalf("secrets = %v, %v", got, err)
	}
	if _, err := a.PullToFolder(bg, "staging", PullOptions{ConfirmAll: true}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(a.RepositoryDir, ".env.staging"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) == "" || containsMeta(string(data)) {
		t.Fatalf(".env.staging = %q", data)
	}
	snapshot, err := a.ReadWorkspace(bg)
	if err != nil || len(snapshot.FileVariables(snapshot.Output)) != 1 {
		t.Fatalf("snapshot = %+v, %v", snapshot, err)
	}
	if err := a.AddVariable(bg, Env("staging"), "", environment.NameKey, "x"); !apperr.Is(err, apperr.CodeVariableNameInvalid) {
		t.Fatalf("a secret took enbu's key: %v", err)
	}
}

func containsMeta(s string) bool {
	const metaPrefix = "enbu:"
	for i := 0; i+len(metaPrefix) <= len(s); i++ {
		if s[i:i+len(metaPrefix)] == metaPrefix {
			return true
		}
	}
	return false
}

// Two environments that end up with one name, say two people creating
// "prod" at once, both carry their storage ID: neither takes the name from the
// other, and the people using them see they must rename one.
func TestEnvironmentsSharingANameAreBothMarked(t *testing.T) {
	t.Parallel()
	a := newAlice(t)
	if err := a.CreateEnvironment(bg, "prod"); err != nil {
		t.Fatal(err)
	}
	s, err := a.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	twin := environment.ResourcePrefix + "00000000-0000-4000-8000-000000000001"
	if _, err := a.changeResource(bg, s, a.openSession, writeRequest{resource: twin, op: "create", change: func(m environment.Content) error {
		m[environment.NameKey] = "PROD"
		return nil
	}}); err != nil {
		t.Fatal(err)
	}
	got := envNames(t, a)
	if len(got) != 3 || got[0] != "PROD-00000000" || got[2] == "prod" || got[1] != "default" {
		t.Fatalf("environments = %v", got)
	}
	if err := a.RenameEnvironment(bg, "PROD-00000000", "prod2"); err != nil {
		t.Fatal(err)
	}
	if got := envNames(t, a); !sameNames(got, "default", "prod", "prod2") {
		t.Fatalf("after renaming one = %v", got)
	}
}

// Concurrent renames settle on one name on every device, without stopping
// reads and writes for a person to choose.
func TestMetadataConflictsSettleTheSameEverywhere(t *testing.T) {
	t.Parallel()
	r := &resourceRead{content: map[string]string{"K": "v"}, conflicts: []merge.Conflict{
		{Key: environment.NameKey, Candidates: []merge.Value{{Text: "zeta"}, {Text: "alpha"}, {Deleted: true}}},
		{Key: environment.DeletedKey, Candidates: []merge.Value{{Deleted: true}, {Deleted: true}}},
		{Key: "K", Candidates: []merge.Value{{Text: "1"}, {Text: "2"}}},
	}}
	settleMetaConflicts(r)
	if r.content[environment.NameKey] != "alpha" || len(r.conflicts) != 1 || r.conflicts[0].Key != "K" {
		t.Fatalf("settled = %+v", r)
	}
	if _, ok := r.content[environment.DeletedKey]; ok {
		t.Fatal("a deletion nobody kept survived")
	}
}

// Storage that stops listing an environment this device has read is caught,
// not shown as a shorter list: the environment stays listed under the name
// this device last read, reading it is a rollback, and the others still work.
func TestHiddenEnvironmentIsARollback(t *testing.T) {
	t.Parallel()
	a := newAlice(t)
	if err := a.CreateEnvironment(bg, "staging"); err != nil {
		t.Fatal(err)
	}
	if err := a.AddVariable(bg, Env("staging"), "", "TOKEN", "v"); err != nil {
		t.Fatal(err)
	}
	hidden := storage.StateScope(mustWorkspace(t, a), resourceOf(t, a, "staging"))
	a.Storage = storagetest.Wrap(a.Storage, storagetest.Hooks{
		Discover: func(ctx context.Context, next storage.Store, kind storage.Kind, scope string) ([]digest.Digest, error) {
			if kind == storage.KindState && scope == hidden {
				return nil, nil
			}
			return next.Discover(ctx, kind, scope)
		},
		FetchHead: func(ctx context.Context, next storage.Store, kind storage.Kind, scope string, rev digest.Digest) ([]byte, error) {
			if kind == storage.KindState && scope == hidden {
				return nil, storage.ErrNotFound
			}
			return next.FetchHead(ctx, kind, scope, rev)
		},
	})
	envs, err := a.ListEnvironments(bg)
	if err != nil || len(envs) != 2 {
		t.Fatalf("environments: %+v %v", envs, err)
	}
	if _, err := a.ListVariables(bg, "staging", ""); !apperr.Is(err, apperr.CodeRollback) {
		t.Fatalf("hidden environment: %v", err)
	}
	if _, err := a.ListVariables(bg, "default", ""); err != nil {
		t.Fatalf("another environment: %v", err)
	}
}

// Without the name it last read, a device cannot tell which environment
// storage hides, so it refuses to list any.
func TestHiddenEnvironmentWithoutAKnownNameStopsTheList(t *testing.T) {
	t.Parallel()
	a := newAlice(t)
	if err := a.CreateEnvironment(bg, "staging"); err != nil {
		t.Fatal(err)
	}
	hidden := storage.StateScope(mustWorkspace(t, a), resourceOf(t, a, "staging"))
	names, err := filepath.Glob(filepath.Join(a.CheckpointDir(), "*.names.json"))
	if err != nil || len(names) != 1 {
		t.Fatalf("name cache: %v %v", names, err)
	}
	if err := os.Remove(names[0]); err != nil {
		t.Fatal(err)
	}
	a.Storage = storagetest.Wrap(a.Storage, storagetest.Hooks{
		Discover: func(ctx context.Context, next storage.Store, kind storage.Kind, scope string) ([]digest.Digest, error) {
			if kind == storage.KindState && scope == hidden {
				return nil, nil
			}
			return next.Discover(ctx, kind, scope)
		},
		FetchHead: func(ctx context.Context, next storage.Store, kind storage.Kind, scope string, rev digest.Digest) ([]byte, error) {
			if kind == storage.KindState && scope == hidden {
				return nil, storage.ErrNotFound
			}
			return next.FetchHead(ctx, kind, scope, rev)
		},
	})
	if _, err := a.ListEnvironments(bg); !apperr.Is(err, apperr.CodeRollback) {
		t.Fatalf("hidden environment: %v", err)
	}
}

func TestSwitchEnvironmentRejectsInvalidName(t *testing.T) {
	t.Parallel()
	a := &App{DataDir: t.TempDir(), RepositoryDir: t.TempDir()}
	err := a.SwitchEnvironment(bg, "bad/name")
	if !apperr.Is(err, apperr.CodeInvalidArgument) {
		t.Fatalf("SwitchEnvironment error = %v, want %q", err, apperr.CodeInvalidArgument)
	}
}

// Which environment a person works in is theirs.
func TestSwitchingIsPersonal(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	bob := approved(t, alice)
	bob.DataDir = t.TempDir()
	if err := alice.CreateEnvironment(bg, "staging"); err != nil {
		t.Fatal(err)
	}
	if current, _ := alice.CurrentEnvironment(bg); current != "staging" {
		t.Fatalf("alice's current = %q", current)
	}
	if current, _ := bob.CurrentEnvironment(bg); current != "default" {
		t.Fatalf("bob's current = %q", current)
	}
	envs, err := alice.ListEnvironments(bg)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range envs {
		if e.IsCurrent != (e.Name == "staging") {
			t.Fatalf("environments = %+v", envs)
		}
	}
	if previous, err := alice.SwitchPrevious(bg); err != nil || previous != "default" {
		t.Fatalf("previous = %q, %v", previous, err)
	}
}

// A local state that cannot be read must stop commands, not send them to
// another environment without a word.
func TestUnreadableLocalStateIsReported(t *testing.T) {
	t.Parallel()
	a := newAlice(t)
	if err := a.CreateEnvironment(bg, "staging"); err != nil {
		t.Fatal(err)
	}
	ws := mustWorkspace(t, a)
	path := config.LocalStatePath(a.LocalStateDir(), ws)
	if err := os.WriteFile(path, []byte("current = [\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if current, err := a.CurrentEnvironment(bg); err == nil {
		t.Fatalf("CurrentEnvironment = %q with a broken local state", current)
	}
}

// Two enbu processes on one device (the CLI beside the desktop app) each
// remember names; neither drops what the other wrote.
func TestNameCacheKeepsWhatAnotherSessionRemembered(t *testing.T) {
	t.Parallel()
	a := newAlice(t)
	cfg, err := a.loadProject()
	if err != nil {
		t.Fatal(err)
	}
	first, err := a.openSessionWith(bg, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	second, err := a.openSessionWith(bg, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	first.loadNames()
	second.loadNames()
	first.rememberName("secrets/one", nil, "one", false)
	second.rememberName("secrets/two", nil, "two", false)
	fresh, err := a.openSessionWith(bg, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer fresh.Close()
	for _, resource := range []string{"secrets/one", "secrets/two"} {
		if _, ok := fresh.cachedName(resource, nil); !ok {
			t.Fatalf("%s lost from the name cache", resource)
		}
	}
}
