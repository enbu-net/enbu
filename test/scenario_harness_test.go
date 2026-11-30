//go:build scenario

package test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	enbuapp "github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/app/apptest"
	enbucli "github.com/enbu-net/enbu/cli"
	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/dotenv"
	"github.com/enbu-net/enbu/pkg/storage"
)

type testUser struct {
	// svc works in a folder and local state of its own, as each member's
	// computer does.
	svc      *enbuapp.App
	keyPair  *age.KeyPair
	name     string
	deviceID string
}

type ScenarioState struct {
	ctx         context.Context
	owner       string
	repo        string
	workDir     string // holds the enbu.toml every member's folder copies
	homes       string // holds each member's folder and local state, for the whole scenario
	registryRef string
	users       map[string]*testUser
	// founder created the workspace and is its first admin. Later users join
	// and are approved by the founder.
	founder *testUser
}

type Step struct {
	name string
	run  func(t *testing.T, s *ScenarioState)
}

func StepFunc(name string, fn func(t *testing.T, s *ScenarioState)) Step {
	return Step{name: name, run: fn}
}

func RunScenario(t *testing.T, steps ...Step) {
	t.Helper()

	origDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	workDir := t.TempDir()
	t.Cleanup(func() { _ = os.Chdir(origDir) })
	if err := os.Chdir(workDir); err != nil {
		t.Fatal(err)
	}

	owner, repo := uniqueRepo(t)
	cfg := config.NewProject()
	cfg.Storage = config.StorageConfig{URL: "oci://localhost:5000/" + owner + "/" + repo + "-enbu", PlainHTTP: true}
	if err := config.SaveProjectTo(workDir, cfg); err != nil {
		t.Fatal(err)
	}
	state := &ScenarioState{
		ctx:         context.Background(),
		owner:       owner,
		repo:        repo,
		workDir:     workDir,
		homes:       t.TempDir(),
		registryRef: fmt.Sprintf("localhost:5000/%s/%s-enbu", owner, repo),
		users:       make(map[string]*testUser),
	}

	for _, step := range steps {
		if ok := t.Run(step.name, func(t *testing.T) {
			step.run(t, state)
		}); !ok {
			t.FailNow()
		}
	}
}

func Users(names ...string) Step {
	return StepFunc(fmt.Sprintf("users %s", strings.Join(names, ", ")), func(t *testing.T, s *ScenarioState) {
		for _, name := range names {
			if _, ok := s.users[name]; ok {
				t.Fatalf("duplicate user %q", name)
			}
			s.users[name] = setupTestUser(t, s.workDir, s.homes, s.owner, s.repo, name)
		}
	})
}

// Register makes user a member: the first user creates the workspace, and every
// later user requests to join and is approved by the founder.
func Register(user string) Step {
	return StepFunc(fmt.Sprintf("%s registers", user), func(t *testing.T, s *ScenarioState) {
		s.register(t, s.user(t, user))
	})
}

// Join makes user request to join without anyone approving it.
func Join(user string) Step {
	return StepFunc(fmt.Sprintf("%s requests to join", user), func(t *testing.T, s *ScenarioState) {
		u := s.user(t, user)
		res, err := u.svc.InitializeRepository(s.ctx, enbuapp.InitOptions{})
		if err != nil {
			t.Fatalf("%s init: %v", user, err)
		}
		if !res.Pending {
			t.Fatalf("%s should be waiting for approval", user)
		}
		u.deviceID = res.DeviceID
	})
}

// Approve has admin approve user's pending join request.
func Approve(admin, user string) Step {
	return StepFunc(fmt.Sprintf("%s approves %s", admin, user), func(t *testing.T, s *ScenarioState) {
		u := s.user(t, user)
		if err := s.user(t, admin).svc.ApproveMember(s.ctx, u.deviceID, ""); err != nil {
			t.Fatalf("%s approves %s: %v", admin, user, err)
		}
		if _, err := u.svc.InitializeRepository(s.ctx, enbuapp.InitOptions{}); err != nil {
			t.Fatalf("%s init after approval: %v", user, err)
		}
	})
}

// Remove has admin remove user from the workspace.
func Remove(admin, user string) Step {
	return StepFunc(fmt.Sprintf("%s removes %s", admin, user), func(t *testing.T, s *ScenarioState) {
		if err := s.user(t, admin).svc.RemoveMember(s.ctx, s.user(t, user).deviceID); err != nil {
			t.Fatalf("%s removes %s: %v", admin, user, err)
		}
	})
}

func (s *ScenarioState) register(t *testing.T, u *testUser) {
	t.Helper()
	res, err := u.svc.InitializeRepository(s.ctx, enbuapp.InitOptions{})
	if err != nil {
		t.Fatalf("%s init: %v", u.name, err)
	}
	u.deviceID = res.DeviceID
	if s.founder == nil {
		if res.Pending {
			t.Fatalf("%s should have created the workspace", u.name)
		}
		s.founder = u
		s.shareConfig(t)
		return
	}
	if !res.Pending {
		return
	}
	if err := s.founder.svc.ApproveMember(s.ctx, res.DeviceID, ""); err != nil {
		t.Fatalf("%s approves %s: %v", s.founder.name, u.name, err)
	}
	if res, err = u.svc.InitializeRepository(s.ctx, enbuapp.InitOptions{}); err != nil || res.Pending {
		t.Fatalf("%s init after approval: pending=%v err=%v", u.name, res != nil && res.Pending, err)
	}
}

// CreateEnvironments has user create envs, then switch to the first, as
// someone setting up a workspace with several environments does.
func CreateEnvironments(user string, envs ...string) Step {
	return StepFunc(fmt.Sprintf("%s creates %s", user, strings.Join(envs, ", ")), func(t *testing.T, s *ScenarioState) {
		u := s.user(t, user)
		for _, env := range envs {
			if err := u.svc.CreateEnvironment(s.ctx, env); err != nil {
				t.Fatalf("%s creates %s: %v", user, env, err)
			}
		}
		if err := u.svc.SwitchEnvironment(s.ctx, envs[0]); err != nil {
			t.Fatalf("%s switches to %s: %v", user, envs[0], err)
		}
	})
}

// Add has user set key in the current environment's .env: pull, change the
// file, send it.
func Add(user, key, value string) Step {
	return AddEnv(user, "", key, value)
}

func AddEnv(user, env, key, value string) Step {
	return StepFunc(fmt.Sprintf("%s sets %s in %q", user, key, env), func(t *testing.T, s *ScenarioState) {
		u := s.user(t, user)
		if err := setVariable(s.ctx, u, env, key, value); err != nil {
			t.Fatalf("%s sets %s: %v", user, key, err)
		}
	})
}

func AddFails(user, key, value string) Step {
	return StepFunc(fmt.Sprintf("%s setting %s fails", user, key), func(t *testing.T, s *ScenarioState) {
		if err := setVariable(s.ctx, s.user(t, user), "", key, value); err == nil {
			t.Fatalf("expected %s setting %s to fail", user, key)
		}
	})
}

func Edit(user, key, value string) Step {
	return Add(user, key, value)
}

func Delete(user, key string) Step {
	return StepFunc(fmt.Sprintf("%s deletes %s", user, key), func(t *testing.T, s *ScenarioState) {
		if err := deleteVariable(s.ctx, s.user(t, user), "", key); err != nil {
			t.Fatalf("%s deletes %s: %v", user, key, err)
		}
	})
}

func Sync(user string) Step {
	return StepFunc(fmt.Sprintf("%s syncs", user), func(t *testing.T, s *ScenarioState) {
		syncSecrets(t, s.ctx, s.user(t, user))
	})
}

func SyncEnv(user, env string) Step {
	return StepFunc(fmt.Sprintf("%s syncs %s", user, env), func(t *testing.T, s *ScenarioState) {
		syncSecretsEnv(t, s.ctx, s.user(t, user), env)
	})
}

func PullFails(user string) Step {
	return StepFunc(fmt.Sprintf("%s pull fails", user), func(t *testing.T, s *ScenarioState) {
		if err := pullExpectFail(t, s.ctx, s.user(t, user)); err == nil {
			t.Fatalf("expected %s pull to fail", user)
		}
	})
}

func PullFailsEnv(user, env string) Step {
	return StepFunc(fmt.Sprintf("%s pull %s fails", user, env), func(t *testing.T, s *ScenarioState) {
		if err := pullExpectFailEnv(t, s.ctx, s.user(t, user), env); err == nil {
			t.Fatalf("expected %s pull %s to fail", user, env)
		}
	})
}

func PullContains(user, expected string) Step {
	return PullContainsAll(user, expected)
}

func PullContainsAll(user string, expected ...string) Step {
	return StepFunc(fmt.Sprintf("%s pull contains %s", user, strings.Join(expected, ", ")), func(t *testing.T, s *ScenarioState) {
		output := pullStdout(t, s.ctx, s.user(t, user))
		for _, want := range expected {
			if !strings.Contains(output, want) {
				t.Fatalf("%s pull missing %q: %s", user, want, output)
			}
		}
	})
}

func PullEnvContainsAll(user, env string, expected ...string) Step {
	return StepFunc(fmt.Sprintf("%s pull %s contains %s", user, env, strings.Join(expected, ", ")), func(t *testing.T, s *ScenarioState) {
		output := pullStdoutEnv(t, s.ctx, s.user(t, user), env)
		for _, want := range expected {
			if !strings.Contains(output, want) {
				t.Fatalf("%s pull %s missing %q: %s", user, env, want, output)
			}
		}
	})
}

func PullDoesNotContain(user string, unexpected ...string) Step {
	return StepFunc(fmt.Sprintf("%s pull excludes %s", user, strings.Join(unexpected, ", ")), func(t *testing.T, s *ScenarioState) {
		output := pullStdout(t, s.ctx, s.user(t, user))
		for _, notWant := range unexpected {
			if strings.Contains(output, notWant) {
				t.Fatalf("%s pull unexpectedly contained %q: %s", user, notWant, output)
			}
		}
	})
}

func PullEnvDoesNotContain(user, env string, unexpected ...string) Step {
	return StepFunc(fmt.Sprintf("%s pull %s excludes %s", user, env, strings.Join(unexpected, ", ")), func(t *testing.T, s *ScenarioState) {
		output := pullStdoutEnv(t, s.ctx, s.user(t, user), env)
		for _, notWant := range unexpected {
			if strings.Contains(output, notWant) {
				t.Fatalf("%s pull %s unexpectedly contained %q: %s", user, env, notWant, output)
			}
		}
	})
}

func (s *ScenarioState) user(t *testing.T, name string) *testUser {
	t.Helper()
	user, ok := s.users[name]
	if !ok {
		t.Fatalf("unknown scenario user %q", name)
	}
	return user
}

func uniqueRepo(t *testing.T) (owner, repo string) {
	t.Helper()
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		t.Fatalf("generating random bytes: %v", err)
	}
	return "test", fmt.Sprintf("%s-%s", strings.ToLower(t.Name()), hex.EncodeToString(b))
}

func setupTestUser(t *testing.T, workDir, homes, owner, repo, username string) *testUser {
	t.Helper()
	// A step is a subtest, whose TempDir goes when the step ends.
	folder := filepath.Join(homes, username, "folder")
	state := filepath.Join(homes, username, "state")
	for _, dir := range []string{folder, state} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	copyConfig(t, workDir, folder)

	kp, err := age.GenerateKeyPair()
	if err != nil {
		t.Fatalf("GenerateKeyPair for %s: %v", username, err)
	}

	cfg, err := config.LoadProjectFrom(folder)
	if err != nil {
		t.Fatalf("loading scenario workspace: %v", err)
	}
	ks := &apptest.Identities{}
	ks.Use(cfg.WorkspaceID, kp.Identity, nil)

	st, err := storage.NewOCI("localhost:5000/"+owner+"/"+repo+"-enbu", nil, true)
	if err != nil {
		t.Fatal(err)
	}
	svc := &enbuapp.App{
		Storage:       st,
		TokenProvider: &mockTokenProvider{accessToken: "", username: username},
		Identities:    ks,
		RepoDetector:  &mockRepoDetector{owner: owner, repo: repo},
		RepositoryDir: folder,
		Runtime:       &enbuapp.Runtime{LocalStateDir: state},
	}

	return &testUser{svc: svc, keyPair: kp, name: username}
}

type mockTokenProvider struct {
	accessToken string
	username    string
}

func (m *mockTokenProvider) LoadToken() (string, string, error) {
	return m.accessToken, m.username, nil
}

type mockRepoDetector struct {
	owner string
	repo  string
}

func (m *mockRepoDetector) LoadRepo() (string, string, error) {
	return m.owner, m.repo, nil
}

func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	readErr := make(chan error, 1)
	go func() {
		_, err := buf.ReadFrom(r)
		readErr <- err
	}()

	origStdout := os.Stdout
	os.Stdout = w
	defer func() {
		os.Stdout = origStdout
		_ = w.Close()
		_ = r.Close()
	}()

	fn()
	if err := w.Close(); err != nil {
		t.Fatalf("closing stdout pipe: %v", err)
	}

	if err := <-readErr; err != nil {
		t.Fatalf("reading stdout: %v", err)
	}
	return buf.String()
}

func pullStdout(t *testing.T, ctx context.Context, user *testUser) string {
	t.Helper()
	return captureStdout(t, func() {
		if err := executeCommand(ctx, user.svc, "pull", "--stdout"); err != nil {
			t.Fatalf("%s pull: %v", user.name, err)
		}
	})
}

func pullStdoutEnv(t *testing.T, ctx context.Context, user *testUser, env string) string {
	t.Helper()
	return captureStdout(t, func() {
		if err := executeCommand(ctx, user.svc, "pull", "--env", env, "--stdout"); err != nil {
			t.Fatalf("%s pull %s: %v", user.name, env, err)
		}
	})
}

func pullExpectFail(t *testing.T, ctx context.Context, user *testUser) error {
	t.Helper()
	devNull, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = devNull.Close() }()

	origStdout := os.Stdout
	os.Stdout = devNull
	defer func() {
		os.Stdout = origStdout
	}()

	return executeCommand(ctx, user.svc, "pull", "--stdout")
}

func pullExpectFailEnv(t *testing.T, ctx context.Context, user *testUser, env string) error {
	t.Helper()
	devNull, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = devNull.Close() }()

	origStdout := os.Stdout
	os.Stdout = devNull
	defer func() {
		os.Stdout = origStdout
	}()

	return executeCommand(ctx, user.svc, "pull", "--env", env, "--stdout")
}

// copyConfig puts from's enbu.toml into the folder to.
func copyConfig(t *testing.T, from, to string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(from, "enbu.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(to, "enbu.toml"), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// shareConfig hands the founder's enbu.toml to every member, as committing it
// does.
func (s *ScenarioState) shareConfig(t *testing.T) {
	t.Helper()
	copyConfig(t, s.founder.svc.RepositoryDir, s.workDir)
	for _, u := range s.users {
		if u != s.founder {
			copyConfig(t, s.workDir, u.svc.RepositoryDir)
		}
	}
}

// changeVariables pulls env into user's folder, lets edit change its .env,
// and sends the file, as a person editing .env and running push does.
func changeVariables(ctx context.Context, u *testUser, env string, edit func(*dotenv.Document) error) error {
	args := []string{"pull", "--yes", "--replace"}
	if env != "" {
		args = append(args, "--env", env)
	}
	// An environment nobody wrote to yet has nothing to pull.
	if err := executeCommand(ctx, u.svc, args...); err != nil && !apperr.Is(err, apperr.CodeArtifactNotFound) {
		return err
	}
	name := env
	if name == "" {
		current, err := u.svc.CurrentEnvironment(ctx)
		if err != nil {
			return err
		}
		name = current
	}
	path := filepath.Join(u.svc.RepositoryDir, config.DefaultOutput(name))
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	existed := err == nil
	doc, err := dotenv.ParseDocument(data)
	if err != nil {
		return err
	}
	if err := edit(doc); err != nil {
		return err
	}
	if !existed && len(doc.Keys()) == 0 {
		return nil
	}
	if err := os.WriteFile(path, doc.Bytes(), 0o600); err != nil {
		return err
	}
	args = []string{"add", path}
	if env != "" {
		args = append(args, "--env", env)
	}
	return executeCommand(ctx, u.svc, args...)
}

func setVariable(ctx context.Context, u *testUser, env, key, value string) error {
	return changeVariables(ctx, u, env, func(doc *dotenv.Document) error { return doc.Set(key, value) })
}

func deleteVariable(ctx context.Context, u *testUser, env, key string) error {
	return changeVariables(ctx, u, env, func(doc *dotenv.Document) error {
		doc.Delete(key)
		return nil
	})
}

func syncSecrets(t *testing.T, ctx context.Context, user *testUser) {
	t.Helper()
	if err := executeCommand(ctx, user.svc, "sync"); err != nil {
		t.Fatalf("%s sync: %v", user.name, err)
	}
}

func syncSecretsEnv(t *testing.T, ctx context.Context, user *testUser, env string) {
	t.Helper()
	if err := executeCommand(ctx, user.svc, "sync", "--env", env); err != nil {
		t.Fatalf("%s sync %s: %v", user.name, env, err)
	}
}

func executeCommand(ctx context.Context, svc *enbuapp.App, args ...string) error {
	cmd := enbucli.NewWithApp("test", svc)
	cmd.SetArgs(args)
	cmd.SetContext(ctx)
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true
	return cmd.Execute()
}
