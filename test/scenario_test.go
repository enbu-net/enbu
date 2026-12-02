//go:build scenario

package test

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/enbu-net/enbu/pkg/apperr"
)

func TestScenario_SingleUserAddPull(t *testing.T) { //nolint:paralleltest // changes the working directory and replaces os.Stdout
	RunScenario(t,
		Users("alice"),
		Register("alice"),
		Add("alice", "DB_HOST", "localhost"),
		Add("alice", "DB_PORT", "5432"),
		PullContainsAll("alice", "DB_HOST=", "localhost", "DB_PORT=", "5432"),
	)
}

func TestScenario_JoinFlowRequiresApproval(t *testing.T) { //nolint:paralleltest // changes the working directory and replaces os.Stdout
	RunScenario(t,
		Users("alice", "bob"),
		Register("alice"),
		Add("alice", "SECRET", "only-for-alice"),
		Join("bob"),
		PullFails("bob"),
		AddFails("bob", "BOB_ONLY", "not-yet"),
		Approve("alice", "bob"),
		// Approval re-encrypts, so nobody needs to push again.
		PullContains("bob", "only-for-alice"),
	)
}

func TestScenario_ThreeUsersSequentialJoin(t *testing.T) { //nolint:paralleltest // changes the working directory and replaces os.Stdout
	RunScenario(t,
		Users("alice", "bob", "charlie"),
		Register("alice"),
		Add("alice", "SHARED_KEY", "initial-value"),
		Join("bob"),
		PullFails("bob"),
		Approve("alice", "bob"),
		PullContains("bob", "initial-value"),
		Add("alice", "NEW_KEY", "after-bob-joined"),
		PullContains("bob", "after-bob-joined"),
		Join("charlie"),
		PullFails("charlie"),
		Approve("alice", "charlie"),
		PullContainsAll("charlie", "initial-value", "after-bob-joined"),
	)
}

func TestScenario_EditUpdatesAValue(t *testing.T) { //nolint:paralleltest // changes the working directory and replaces os.Stdout
	RunScenario(t,
		Users("alice"),
		Register("alice"),
		Add("alice", "API_KEY", "old-key"),
		PullContains("alice", "old-key"),
		Edit("alice", "API_KEY", "new-key"),
		PullDoesNotContain("alice", "old-key"),
		PullContains("alice", "new-key"),
	)
}

func TestScenario_DeleteSecret(t *testing.T) { //nolint:paralleltest // changes the working directory and replaces os.Stdout
	RunScenario(t,
		Users("alice"),
		Register("alice"),
		Add("alice", "API_KEY", "sk-secret"),
		Add("alice", "DATABASE_URL", "postgres://prod/app"),
		Delete("alice", "API_KEY"),
		PullDoesNotContain("alice", "API_KEY=", "sk-secret"),
		PullContainsAll("alice", "DATABASE_URL=", "postgres://prod/app"),
	)
}

func TestScenario_DeleteMissingSecretIsNoop(t *testing.T) { //nolint:paralleltest // changes the working directory and replaces os.Stdout
	RunScenario(t,
		Users("alice"),
		Register("alice"),
		Add("alice", "DATABASE_URL", "postgres://prod/app"),
		Delete("alice", "MISSING_KEY"),
		PullContainsAll("alice", "DATABASE_URL=", "postgres://prod/app"),
	)
}

func TestScenario_DeleteBeforeFirstSecretIsNoop(t *testing.T) { //nolint:paralleltest // changes the working directory and replaces os.Stdout
	RunScenario(t,
		Users("alice"),
		Register("alice"),
		Delete("alice", "MISSING_KEY"),
		PullFails("alice"),
	)
}

func TestScenario_SpecialCharacterValues(t *testing.T) { //nolint:paralleltest // changes the working directory and replaces os.Stdout
	testCases := []struct{ key, value string }{
		{"JAPANESE", "日本語のシークレット"},
		{"EMOJI", "🔑🔒✨"},
		{"NEWLINES", "line1\\nline2\\nline3"},
		{"QUOTES", `he said "hello"`},
		{"EQUALS", "key=value=extra"},
		{"SPACES", "  leading and trailing  "},
		{"EMPTY", ""},
		{"URL", "postgres://user:p@ss@host:5432/db?sslmode=require"},
	}

	steps := []Step{
		Users("alice"),
		Register("alice"),
	}
	for _, tc := range testCases {
		steps = append(steps, Add("alice", tc.key, tc.value))
	}
	for _, tc := range testCases {
		steps = append(steps, PullContains("alice", tc.key+"="))
	}
	steps = append(steps,
		PullContains("alice", "日本語のシークレット"),
		PullContains("alice", "🔑🔒✨"),
	)

	RunScenario(t, steps...)
}

func TestScenario_ManySecrets(t *testing.T) { //nolint:paralleltest // changes the working directory and replaces os.Stdout
	steps := []Step{
		Users("alice"),
		Register("alice"),
	}

	const count = 50
	for i := range count {
		steps = append(steps, Add("alice", fmt.Sprintf("SECRET_%03d", i), fmt.Sprintf("value-%d", i)))
	}

	steps = append(steps, StepFunc("alice sees all added secret keys", func(t *testing.T, s *ScenarioState) {
		output := pullStdout(t, s.ctx, s.user(t, "alice"))
		for i := range count {
			key := fmt.Sprintf("SECRET_%03d", i)
			if !strings.Contains(output, key+"=") {
				t.Fatalf("missing %s after adding %d secrets", key, count)
			}
		}
	}))

	RunScenario(t, steps...)
}

func TestScenario_PullNoSecrets(t *testing.T) { //nolint:paralleltest // changes the working directory and replaces os.Stdout
	RunScenario(t,
		Users("alice"),
		Register("alice"),
		PullFails("alice"),
	)
}

func TestScenario_PushWithNothingChangedIdempotent(t *testing.T) { //nolint:paralleltest // changes the working directory and replaces os.Stdout
	RunScenario(t,
		Users("alice", "bob"),
		Register("alice"),
		Register("bob"),
		Add("alice", "KEY", "value"),
		Push("alice"),
		Push("alice"),
		Push("bob"),
		PullContains("alice", "value"),
		PullContains("bob", "value"),
	)
}

// Storage has no compare-and-swap, so concurrent writers publish side by side.
// Every add that reports success must still be there afterwards, for everyone.
func TestScenario_ConcurrentAdds(t *testing.T) { //nolint:paralleltest // changes the working directory and replaces os.Stdout
	names := []string{"alice", "bob", "carol", "dave"}
	steps := []Step{Users(names...)}
	for _, n := range names {
		steps = append(steps, Register(n))
	}
	steps = append(steps, Add("alice", "SEED", "initial"))
	steps = append(steps,
		StepFunc("everyone adds distinct keys at the same time, three rounds", func(t *testing.T, s *ScenarioState) {
			for round := range 3 {
				var wg sync.WaitGroup
				errs := make([]error, len(names))
				for i, n := range names {
					wg.Go(func() {
						key := fmt.Sprintf("FROM_%s_%d", strings.ToUpper(n), round)
						errs[i] = setVariable(s.ctx, s.user(t, n), "", key, key+"-data")
					})
				}
				wg.Wait()
				for i, err := range errs {
					if err != nil {
						t.Fatalf("%s's add failed in round %d: %v", names[i], round, err)
					}
				}
			}
		}),
		StepFunc("nothing a successful add wrote is lost, for anyone", func(t *testing.T, s *ScenarioState) {
			for _, reader := range names {
				output := pullStdout(t, s.ctx, s.user(t, reader))
				if !strings.Contains(output, "SEED") {
					t.Fatalf("%s lost SEED: %s", reader, output)
				}
				for _, n := range names {
					for round := range 3 {
						if key := fmt.Sprintf("FROM_%s_%d", strings.ToUpper(n), round); !strings.Contains(output, key) {
							t.Fatalf("%s does not see %s: %s", reader, key, output)
						}
					}
				}
			}
		}),
	)
	RunScenario(t, steps...)
}

// Two people changing one key at the same time is the one case that needs a
// person: a push that finds the other change refuses, and pushes that raced
// keep both values until someone chooses.
func TestScenario_ConcurrentEditsOfOneKeyNeedAChoice(t *testing.T) { //nolint:paralleltest // changes the working directory and replaces os.Stdout
	RunScenario(t,
		Users("alice", "bob"),
		Register("alice"),
		Register("bob"),
		Add("alice", "KEY", "original"),
		StepFunc("both edit KEY at the same time", func(t *testing.T, s *ScenarioState) {
			var wg sync.WaitGroup
			errs := make([]error, 2)
			for i, n := range []string{"alice", "bob"} {
				wg.Go(func() {
					errs[i] = setVariable(s.ctx, s.user(t, n), "", "KEY", n+"-value")
				})
			}
			wg.Wait()
			refused := 0
			for i, err := range errs {
				switch {
				case err == nil:
				case apperr.Is(err, apperr.CodeFileConflict):
					refused++
				default:
					t.Fatalf("edit %d failed: %v", i, err)
				}
			}
			if refused == 2 {
				t.Fatal("both pushes were refused")
			}
		}),
		StepFunc("the key waits for a decision and neither value is lost", func(t *testing.T, s *ScenarioState) {
			alice := s.user(t, "alice")
			// The editors raced, so the registry may have serialized them; settle
			// whichever way it went.
			err := executeCommand(s.ctx, alice.svc, "pull")
			if err == nil {
				if out := pullStdout(t, s.ctx, alice); !strings.Contains(out, "-value") {
					t.Fatalf("an edit was lost: %s", out)
				}
				return
			}
			if !strings.Contains(err.Error(), "differently") {
				t.Fatalf("unexpected error: %v", err)
			}
			set, lerr := alice.svc.ListConflicts(s.ctx, "")
			if lerr != nil || len(set.Conflicts) != 1 {
				t.Fatalf("listing conflicts: %+v %v", set, lerr)
			}
			// Deciding without the listing's id is refused; with it the choice goes through.
			if err := executeCommand(s.ctx, alice.svc, "resolve", "--pick", "KEY=1"); err == nil {
				t.Fatal("resolve without --seen was accepted")
			}
			if err := executeCommand(s.ctx, alice.svc, "resolve", "--seen", set.ID, "--pick", "KEY=1"); err != nil {
				t.Fatalf("resolve: %v", err)
			}
			for _, n := range []string{"alice", "bob"} {
				if out := pullStdout(t, s.ctx, s.user(t, n)); !strings.Contains(out, "-value") {
					t.Fatalf("%s sees %s after resolving", n, out)
				}
			}
		}),
	)
}

func TestScenario_AddAfterPushPreservesRecipients(t *testing.T) { //nolint:paralleltest // changes the working directory and replaces os.Stdout
	RunScenario(t,
		Users("alice", "bob"),
		Register("alice"),
		Add("alice", "FIRST", "first-value"),
		Register("bob"),
		Push("alice"),
		Add("bob", "SECOND", "second-value"),
		PullContainsAll("alice", "first-value", "second-value"),
		PullContainsAll("bob", "first-value", "second-value"),
	)
}

func TestScenario_PendingDeviceCannotAddUntilApproved(t *testing.T) { //nolint:paralleltest // changes the working directory and replaces os.Stdout
	RunScenario(t,
		Users("alice", "bob"),
		Register("alice"),
		Add("alice", "DATABASE_URL", "postgres://prod/app"),
		Join("bob"),
		AddFails("bob", "BOB_ONLY", "not-yet"),
		Approve("alice", "bob"),
		Add("bob", "BOB_ONLY", "after-approval"),
		PullContainsAll("alice", "DATABASE_URL", "BOB_ONLY", "after-approval"),
		PullContainsAll("bob", "DATABASE_URL", "BOB_ONLY", "after-approval"),
	)
}

func TestScenario_RemovedMemberLosesAccess(t *testing.T) { //nolint:paralleltest // changes the working directory and replaces os.Stdout
	RunScenario(t,
		Users("alice", "bob"),
		Register("alice"),
		Register("bob"),
		Add("alice", "KEY", "before-removal"),
		PullContains("bob", "before-removal"),
		Remove("alice", "bob"),
		PullFails("bob"),
		AddFails("bob", "LATE", "after-removal"),
		Add("alice", "AFTER", "after-removal"),
		PullContainsAll("alice", "before-removal", "after-removal"),
	)
}

func TestScenario_PushBeforeFirstSecretThenTeamCanPull(t *testing.T) { //nolint:paralleltest // changes the working directory and replaces os.Stdout
	RunScenario(t,
		Users("alice", "bob"),
		Register("alice"),
		Register("bob"),
		Push("alice"),
		Add("alice", "FIRST_SECRET", "created-after-empty-push"),
		PullContains("bob", "created-after-empty-push"),
	)
}

func TestScenario_RotateSharedSecretForWholeTeam(t *testing.T) { //nolint:paralleltest // changes the working directory and replaces os.Stdout
	RunScenario(t,
		Users("alice", "bob", "charlie"),
		Register("alice"),
		Register("bob"),
		Add("alice", "API_TOKEN", "old-token"),
		Add("alice", "UNCHANGED", "still-here"),
		Push("alice"),
		Register("charlie"),
		Push("bob"),
		Edit("charlie", "API_TOKEN", "new-token"),
		PullDoesNotContain("alice", "old-token"),
		PullContainsAll("alice", "API_TOKEN", "new-token", "UNCHANGED", "still-here"),
		PullDoesNotContain("bob", "old-token"),
		PullContainsAll("bob", "API_TOKEN", "new-token", "UNCHANGED", "still-here"),
		PullDoesNotContain("charlie", "old-token"),
		PullContainsAll("charlie", "API_TOKEN", "new-token", "UNCHANGED", "still-here"),
	)
}

func TestScenario_FullLifecycleMultiStage(t *testing.T) { //nolint:paralleltest // changes the working directory and replaces os.Stdout
	RunScenario(t,
		Users("founder", "early-hire", "intern", "contractor"),
		Register("founder"),
		Add("founder", "DB_URL", "postgres://prod:5432/app"),
		Add("founder", "STRIPE_KEY", "sk_live_xxx"),
		Join("early-hire"),
		PullFails("early-hire"),
		Approve("founder", "early-hire"),
		PullContains("early-hire", "sk_live_xxx"),
		Add("early-hire", "REDIS_URL", "redis://cache:6379"),
		Add("early-hire", "SENTRY_DSN", "https://sentry.io/xxx"),
		PullContainsAll("founder", "REDIS_URL", "SENTRY_DSN"),
		Register("intern"),
		Push("early-hire"),
		PullContains("intern", "postgres://prod:5432/app"),
		Add("intern", "INTERN_TEST", "test-value"),
		Register("contractor"),
		Push("founder"),
		PullContainsAll("founder", "DB_URL", "STRIPE_KEY", "REDIS_URL", "SENTRY_DSN", "INTERN_TEST"),
		PullContainsAll("early-hire", "DB_URL", "STRIPE_KEY", "REDIS_URL", "SENTRY_DSN", "INTERN_TEST"),
		PullContainsAll("intern", "DB_URL", "STRIPE_KEY", "REDIS_URL", "SENTRY_DSN", "INTERN_TEST"),
		PullContainsAll("contractor", "DB_URL", "STRIPE_KEY", "REDIS_URL", "SENTRY_DSN", "INTERN_TEST"),
	)
}

func TestScenario_HistoryAddRestore(t *testing.T) { //nolint:paralleltest // changes the working directory and replaces os.Stdout
	RunScenario(t,
		Users("alice"),
		Register("alice"),
		Add("alice", "DB_HOST", "original-value"),
		StepFunc("sleep 1s for distinct snapshot timestamp", func(t *testing.T, s *ScenarioState) {
			// Snapshots are tagged with unix timestamp (1s resolution).
			// Without this sleep, add and edit land on the same second
			// and the second snapshot tag silently overwrites the first.
			time.Sleep(1100 * time.Millisecond)
		}),
		Edit("alice", "DB_HOST", "updated-value"),
		PullContains("alice", "updated-value"),
		StepFunc("history has 2 entries", func(t *testing.T, s *ScenarioState) {
			entries, err := s.user(t, "alice").svc.ListHistory(s.ctx, "")
			if err != nil {
				t.Fatalf("ListHistory: %v", err)
			}
			if len(entries) != 2 {
				t.Fatalf("expected 2 history entries, got %d", len(entries))
			}
		}),
		StepFunc("restore to version 1", func(t *testing.T, s *ScenarioState) {
			if err := executeCommand(s.ctx, s.user(t, "alice").svc, "history", "restore", "1"); err != nil {
				t.Fatalf("history restore: %v", err)
			}
		}),
		PullContains("alice", "original-value"),
		PullDoesNotContain("alice", "updated-value"),
	)
}
