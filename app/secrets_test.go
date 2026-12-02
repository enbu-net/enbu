package app

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/app/apptest"
	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

const testWorkspaceID = "11111111-1111-4111-8111-111111111111"

func newMemRegistry() storage.Store { return storagetest.NewMemory() }

type staticTokenProvider struct{ token, username string }

func (s *staticTokenProvider) LoadToken() (string, string, error) { return s.token, s.username, nil }

type staticRepoDetector struct{ owner, repo string }

func (s *staticRepoDetector) LoadRepo(context.Context, string) (string, string, error) {
	return s.owner, s.repo, nil
}

// newTestApp builds an App wired with in-memory doubles.
// It registers kp as both the recipient and the stored private key,
// and pushes a single secret under the given env if secrets != nil.
func newTestApp(t *testing.T, owner, repo, env string, kp *age.KeyPair, secrets map[string]string) *App {
	t.Helper()
	reg := newMemRegistry()
	ks := &apptest.Identities{}

	// store private key
	ks.Use(testWorkspaceID, kp.Identity, nil)

	a := &App{
		Storage:       reg,
		TokenProvider: &staticTokenProvider{token: "tok", username: "alice"},
		RepoDetector:  &staticRepoDetector{owner: owner, repo: repo},
		Identities:    ks,
		DataDir:       t.TempDir(),
	}

	prepareApp(t, a, env)
	// Bootstrap the workspace the way a real first device does: this creates the
	// signing key and the genesis Control, with kp as the founder's recipient.
	if _, err := a.InitializeRepository(context.Background(), InitOptions{}); err != nil {
		t.Fatalf("initialize workspace: %v", err)
	}
	if env != DefaultEnvironment {
		if err := a.CreateEnvironment(context.Background(), env); err != nil {
			t.Fatalf("create environment %s: %v", env, err)
		}
	}

	// pre-populate secrets if provided
	for k, v := range secrets {
		if err := a.AddVariable(context.Background(), Env(env), "", k, v); err != nil {
			t.Fatalf("AddSecret %s: %v", k, err)
		}
	}

	return a
}

func mustKeyPair(t *testing.T) *age.KeyPair {
	t.Helper()
	kp, err := age.GenerateKeyPair()
	if err != nil {
		t.Fatalf("GenerateKeyPair: %v", err)
	}
	return kp
}

// --- tests ---

func TestListSecrets_ReturnsStoredSecrets(t *testing.T) {
	t.Parallel()
	kp := mustKeyPair(t)
	a := newTestApp(t, "owner", "repo", "default", kp, map[string]string{"FOO": "bar", "BAZ": "qux"})

	secrets, err := a.ListVariables(context.Background(), "default", "")
	if err != nil {
		t.Fatalf("ListSecrets: %v", err)
	}
	if secrets["FOO"] != "bar" || secrets["BAZ"] != "qux" {
		t.Fatalf("unexpected secrets: %v", secrets)
	}
}

func TestSecretNamesSupportUnicodeLetters(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	for _, name := range []string{"", "BAD-NAME", "1START", "BAD\nKEY"} {
		if err := alice.AddVariable(context.Background(), Env("default"), "", name, "value"); !apperr.Is(err, apperr.CodeVariableNameInvalid) {
			t.Errorf("AddSecret(%q) = %v", name, err)
		} else if payload := apperr.PayloadOf(err); payload.Params["key"] != strconv.QuoteToASCII(name) || !strings.Contains(payload.Message, payload.Params["key"]) {
			t.Errorf("AddSecret(%q) payload = %+v", name, payload)
		}
	}
	if err := alice.AddVariable(context.Background(), Env("default"), "", "こんにちは", "Hello"); err != nil {
		t.Fatalf("AddSecret(Japanese) = %v", err)
	}
	if err := alice.EditVariable(context.Background(), Env("default"), "", "こんにちは", "こんにちは"); err != nil {
		t.Fatalf("EditSecret(Japanese) = %v", err)
	}
	if _, err := alice.ImportVariables(context.Background(), Env("default"), map[string]string{"GOOD": "value", "日本語_2": "value"}, false); err != nil {
		t.Fatalf("ImportVariables(Japanese) = %v", err)
	}
	secrets, err := alice.ListVariables(context.Background(), "default", "")
	if err != nil || len(secrets) != 4 || secrets["KEY"] != "v1" || secrets["こんにちは"] != "こんにちは" || secrets["日本語_2"] != "value" {
		t.Fatalf("unicode names did not persist: %v, %v", secrets, err)
	}
}

func TestListSecrets_ReturnsEmptyMapWhenNoSecrets(t *testing.T) {
	t.Parallel()
	kp := mustKeyPair(t)
	a := newTestApp(t, "owner", "repo", "default", kp, nil)

	secrets, err := a.ListVariables(context.Background(), "default", "")
	if err != nil {
		t.Fatalf("ListSecrets: %v", err)
	}
	if len(secrets) != 0 {
		t.Fatalf("expected empty map, got: %v", secrets)
	}
}

func TestPullDotEnvReturnsTheFile(t *testing.T) {
	t.Parallel()
	kp := mustKeyPair(t)
	a := newTestApp(t, "owner", "repo", "default", kp, map[string]string{"KEY": "value"})

	dotenv, _, count, err := a.PullDotEnv(context.Background(), "default")
	if err != nil {
		t.Fatalf("PullSecrets: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected count=1, got %d", count)
	}
	if !strings.Contains(string(dotenv), `KEY="value"`) {
		t.Fatalf("unexpected dotenv: %s", dotenv)
	}
}

func TestPullSecrets_ErrorWhenWrongKey(t *testing.T) {
	t.Parallel()
	kp := mustKeyPair(t)
	a := newTestApp(t, "owner", "repo", "default", kp, map[string]string{"KEY": "value"})

	// replace stored key with a different identity (cannot decrypt)
	other := mustKeyPair(t)
	ks := &apptest.Identities{}
	ks.Use(testWorkspaceID, other.Identity, nil)
	a.Identities = ks

	_, _, _, err := a.PullDotEnv(context.Background(), "default")
	if err == nil {
		t.Fatal("expected decryption error with wrong key")
	}
}

func prepareApp(t *testing.T, a *App, env string) {
	t.Helper()
	if a.RepositoryDir == "" {
		a.RepositoryDir = t.TempDir()
	}
	// Every test shares testWorkspaceID, so each device needs its own trust
	// root and checkpoints.
	if a.DataDir == "" {
		a.DataDir = t.TempDir()
	}
	cfg := config.NewProject()
	cfg.WorkspaceID = testWorkspaceID
	cfg.Storage = "local:///unused"
	if err := config.SaveProjectTo(a.RepositoryDir, cfg); err != nil {
		t.Fatal(err)
	}
}

func TestListVariablesOfAnswersLikeListVariablesForEach(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	alice := newAlice(t)
	if err := alice.AddVariable(ctx, Env("default"), "", "FIRST", "one"); err != nil {
		t.Fatal(err)
	}
	if err := alice.CreateEnvironment(ctx, "staging"); err != nil {
		t.Fatal(err)
	}
	if err := alice.AddVariable(ctx, Env("staging"), "", "OTHER", "two"); err != nil {
		t.Fatal(err)
	}
	envs := []string{"default", "staging", "missing"}
	results, err := alice.ListVariablesOf(ctx, envs)
	if err != nil || len(results) != len(envs) {
		t.Fatalf("ListVariablesOf = %v, %v", results, err)
	}
	for i, env := range envs {
		want, wantErr := alice.ListVariables(ctx, env, "")
		if apperr.CodeOf(results[i].Err) != apperr.CodeOf(wantErr) || len(results[i].Variables) != len(want) {
			t.Fatalf("%s: got %v, %v; ListVariables %v, %v", env, results[i].Variables, results[i].Err, want, wantErr)
		}
		for k, v := range want {
			if results[i].Variables[k] != v {
				t.Fatalf("%s: got %v want %v", env, results[i].Variables, want)
			}
		}
	}
	if !apperr.Is(results[2].Err, apperr.CodeEnvironmentMissing) {
		t.Fatalf("missing environment: %v", results[2].Err)
	}
}
