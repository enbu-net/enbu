//go:build scenario

package test

import (
	"strings"
	"sync"
	"testing"
)

func TestScenario_EnvironmentSecretsAreIsolated(t *testing.T) { //nolint:paralleltest // changes the working directory and replaces os.Stdout
	RunScenario(t,
		Users("alice", "bob"),
		Register("alice"),
		CreateEnvironments("alice", "dev", "prod"),
		Register("bob"),
		AddEnv("alice", "dev", "API_KEY", "dev-secret"),
		AddEnv("alice", "prod", "API_KEY", "prod-secret"),
		PullEnvContainsAll("alice", "dev", "API_KEY", "dev-secret"),
		PullEnvDoesNotContain("alice", "dev", "prod-secret"),
		PullEnvContainsAll("alice", "prod", "API_KEY", "prod-secret"),
		PullEnvDoesNotContain("alice", "prod", "dev-secret"),
		PullEnvContainsAll("bob", "dev", "dev-secret"),
		PullEnvContainsAll("bob", "prod", "prod-secret"),
	)
}

func TestScenario_MultiEnvironmentSameRecipient(t *testing.T) { //nolint:paralleltest // changes the working directory and replaces os.Stdout
	RunScenario(t,
		Users("alice", "bob"),
		Register("alice"),
		CreateEnvironments("alice", "dev", "staging", "prod"),
		Register("bob"),
		AddEnv("alice", "dev", "DB_URL", "postgres://dev/app"),
		AddEnv("alice", "staging", "DB_URL", "postgres://staging/app"),
		AddEnv("alice", "prod", "DB_URL", "postgres://prod/app"),
		PullEnvContainsAll("bob", "dev", "postgres://dev/app"),
		PullEnvContainsAll("bob", "staging", "postgres://staging/app"),
		PullEnvContainsAll("bob", "prod", "postgres://prod/app"),
		PullEnvDoesNotContain("bob", "dev", "postgres://prod/app"),
		PullEnvDoesNotContain("bob", "prod", "postgres://dev/app"),
	)
}

func TestScenario_EnvironmentIndependentEditsAndDeletes(t *testing.T) { //nolint:paralleltest // changes the working directory and replaces os.Stdout
	RunScenario(t,
		Users("alice"),
		Register("alice"),
		CreateEnvironments("alice", "dev", "prod"),
		AddEnv("alice", "dev", "API_KEY", "dev-key"),
		AddEnv("alice", "prod", "API_KEY", "prod-key"),
		AddEnv("alice", "dev", "EXTRA", "dev-extra"),
		StepFunc("edit dev does not affect prod", func(t *testing.T, s *ScenarioState) {
			if err := setVariable(s.ctx, s.user(t, "alice"), "dev", "API_KEY", "dev-key-v2"); err != nil {
				t.Fatalf("edit dev: %v", err)
			}
			devOut := pullStdoutEnv(t, s.ctx, s.user(t, "alice"), "dev")
			if !strings.Contains(devOut, "dev-key-v2") {
				t.Fatalf("dev should have updated key: %s", devOut)
			}
			prodOut := pullStdoutEnv(t, s.ctx, s.user(t, "alice"), "prod")
			if !strings.Contains(prodOut, "prod-key") {
				t.Fatalf("prod should still have original key: %s", prodOut)
			}
			if strings.Contains(prodOut, "dev-key-v2") {
				t.Fatal("prod should not contain dev value")
			}
		}),
		StepFunc("delete from dev does not affect prod", func(t *testing.T, s *ScenarioState) {
			if err := deleteVariable(s.ctx, s.user(t, "alice"), "dev", "EXTRA"); err != nil {
				t.Fatalf("delete dev EXTRA: %v", err)
			}
			devOut := pullStdoutEnv(t, s.ctx, s.user(t, "alice"), "dev")
			if strings.Contains(devOut, "EXTRA") {
				t.Fatal("dev should not have EXTRA after delete")
			}
			prodOut := pullStdoutEnv(t, s.ctx, s.user(t, "alice"), "prod")
			if !strings.Contains(prodOut, "prod-key") {
				t.Fatal("prod should be unaffected")
			}
		}),
	)
}

func TestScenario_ApprovalReEncryptsEveryEnvironment(t *testing.T) { //nolint:paralleltest // changes the working directory and replaces os.Stdout
	RunScenario(t,
		Users("alice", "bob", "charlie"),
		Register("alice"),
		CreateEnvironments("alice", "dev", "prod"),
		AddEnv("alice", "dev", "SECRET", "dev-value"),
		AddEnv("alice", "prod", "SECRET", "prod-value"),
		Join("bob"),
		Join("charlie"),
		PullFailsEnv("bob", "dev"),
		PullFailsEnv("charlie", "prod"),
		Approve("alice", "bob"),
		Approve("alice", "charlie"),
		PullEnvContainsAll("bob", "dev", "dev-value"),
		PullEnvContainsAll("bob", "prod", "prod-value"),
		PullEnvContainsAll("charlie", "dev", "dev-value"),
		PullEnvContainsAll("charlie", "prod", "prod-value"),
	)
}

func TestScenario_LateJoinerGetsAllEnvironments(t *testing.T) { //nolint:paralleltest // changes the working directory and replaces os.Stdout
	RunScenario(t,
		Users("alice", "bob", "charlie"),
		Register("alice"),
		CreateEnvironments("alice", "dev", "staging"),
		Register("bob"),
		AddEnv("alice", "dev", "KEY", "dev-val"),
		AddEnv("alice", "staging", "KEY", "staging-val"),
		Push("alice"),
		PullEnvContainsAll("bob", "dev", "dev-val"),
		PullEnvContainsAll("bob", "staging", "staging-val"),
		Join("charlie"),
		PullFailsEnv("charlie", "dev"),
		Approve("alice", "charlie"),
		PullEnvContainsAll("charlie", "dev", "dev-val"),
		PullEnvContainsAll("charlie", "staging", "staging-val"),
	)
}

func TestScenario_ConcurrentPushesOnDifferentEnvironments(t *testing.T) { //nolint:paralleltest // changes the working directory and replaces os.Stdout
	RunScenario(t,
		Users("alice", "bob", "charlie"),
		Register("alice"),
		CreateEnvironments("alice", "dev", "prod"),
		Register("bob"),
		AddEnv("alice", "dev", "DEV_KEY", "dev-123"),
		AddEnv("alice", "prod", "PROD_KEY", "prod-456"),
		Register("charlie"),
		StepFunc("alice pushes dev and prod concurrently", func(t *testing.T, s *ScenarioState) {
			alice := s.user(t, "alice")
			var wg sync.WaitGroup
			var err1, err2 error
			wg.Add(2)
			go func() {
				defer wg.Done()
				err1 = executeCommand(s.ctx, alice.svc, "push", "--env", "dev")
			}()
			go func() {
				defer wg.Done()
				err2 = executeCommand(s.ctx, alice.svc, "push", "--env", "prod")
			}()
			wg.Wait()
			if err1 != nil {
				t.Fatalf("push dev failed: %v", err1)
			}
			if err2 != nil {
				t.Fatalf("push prod failed: %v", err2)
			}
		}),
		PullEnvContainsAll("charlie", "dev", "DEV_KEY", "dev-123"),
		PullEnvContainsAll("charlie", "prod", "PROD_KEY", "prod-456"),
	)
}

func TestScenario_DefaultEnvironmentUsedWhenNoEnvFlag(t *testing.T) { //nolint:paralleltest // changes the working directory and replaces os.Stdout
	RunScenario(t,
		Users("alice"),
		Register("alice"),
		CreateEnvironments("alice", "dev", "prod"),
		Add("alice", "DEFAULT_KEY", "goes-to-dev"),
		PullEnvContainsAll("alice", "dev", "DEFAULT_KEY", "goes-to-dev"),
		PullEnvDoesNotContain("alice", "prod", "DEFAULT_KEY"),
	)
}

func TestScenario_EnvFlagOverridesDefault(t *testing.T) { //nolint:paralleltest // changes the working directory and replaces os.Stdout
	RunScenario(t,
		Users("alice"),
		Register("alice"),
		CreateEnvironments("alice", "dev", "prod"),
		Add("alice", "DEV_ONLY", "dev-val"),
		AddEnv("alice", "prod", "PROD_ONLY", "prod-val"),
		PullEnvContainsAll("alice", "dev", "DEV_ONLY"),
		PullEnvDoesNotContain("alice", "dev", "PROD_ONLY"),
		PullEnvContainsAll("alice", "prod", "PROD_ONLY"),
		PullEnvDoesNotContain("alice", "prod", "DEV_ONLY"),
	)
}

func TestScenario_EditInOneEnvDoesNotAffectOther(t *testing.T) { //nolint:paralleltest // changes the working directory and replaces os.Stdout
	RunScenario(t,
		Users("alice", "bob"),
		Register("alice"),
		CreateEnvironments("alice", "dev", "prod"),
		Register("bob"),
		AddEnv("alice", "dev", "SHARED_KEY", "original"),
		AddEnv("alice", "prod", "SHARED_KEY", "original"),
		StepFunc("bob edits dev only", func(t *testing.T, s *ScenarioState) {
			if err := setVariable(s.ctx, s.user(t, "bob"), "dev", "SHARED_KEY", "updated-by-bob"); err != nil {
				t.Fatalf("bob edit dev: %v", err)
			}
		}),
		PullEnvContainsAll("alice", "dev", "updated-by-bob"),
		PullEnvDoesNotContain("alice", "prod", "updated-by-bob"),
		PullEnvContainsAll("alice", "prod", "original"),
	)
}

func TestScenario_PushOnEmptyEnvironmentIsNoop(t *testing.T) { //nolint:paralleltest // changes the working directory and replaces os.Stdout
	RunScenario(t,
		Users("alice", "bob"),
		Register("alice"),
		CreateEnvironments("alice", "dev", "empty"),
		Register("bob"),
		AddEnv("alice", "dev", "KEY", "value"),
		PushEnv("alice", "empty"),
		PullEnvContainsAll("alice", "dev", "KEY", "value"),
		PullEnvDoesNotContain("alice", "empty", "KEY"),
	)
}

func TestScenario_ManyUsersAllEnvironments(t *testing.T) { //nolint:paralleltest // changes the working directory and replaces os.Stdout
	RunScenario(t,
		Users("alice", "bob", "charlie", "dave", "eve"),
		Register("alice"),
		CreateEnvironments("alice", "dev", "staging", "prod"),
		Register("bob"),
		Register("charlie"),
		Register("dave"),
		Register("eve"),
		AddEnv("alice", "dev", "TOKEN", "dev-token"),
		AddEnv("alice", "staging", "TOKEN", "staging-token"),
		AddEnv("alice", "prod", "TOKEN", "prod-token"),
		PullEnvContainsAll("bob", "dev", "dev-token"),
		PullEnvContainsAll("charlie", "staging", "staging-token"),
		PullEnvContainsAll("dave", "prod", "prod-token"),
		PullEnvContainsAll("eve", "dev", "dev-token"),
		PullEnvContainsAll("eve", "staging", "staging-token"),
		PullEnvContainsAll("eve", "prod", "prod-token"),
	)
}

func TestScenario_DeleteAllSecretsInEnvironment(t *testing.T) { //nolint:paralleltest // changes the working directory and replaces os.Stdout
	RunScenario(t,
		Users("alice"),
		Register("alice"),
		CreateEnvironments("alice", "dev", "prod"),
		AddEnv("alice", "dev", "KEY1", "val1"),
		AddEnv("alice", "dev", "KEY2", "val2"),
		AddEnv("alice", "prod", "PROD_KEY", "prod-val"),
		StepFunc("delete all dev secrets", func(t *testing.T, s *ScenarioState) {
			alice := s.user(t, "alice")
			if err := deleteVariable(s.ctx, alice, "dev", "KEY1"); err != nil {
				t.Fatal(err)
			}
			if err := deleteVariable(s.ctx, alice, "dev", "KEY2"); err != nil {
				t.Fatal(err)
			}
		}),
		PullEnvContainsAll("alice", "prod", "PROD_KEY", "prod-val"),
	)
}
