package simulation

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

type pair struct {
	devices  [2]*app.App
	remotes  [2]*Store
	location app.ArtifactLocation
	id       artifact.ID
	base     []artifact.Version
}

func runSeed(t *testing.T, tape *Tape, steps int) {
	t.Helper()
	scheduler := NewScheduler(tape)
	scheduler.Hold = "publish"
	var budget int
	artifactOK(t, tape.Value("steps", nil, func() (any, error) { return steps, nil }, &budget))
	if budget <= 0 {
		t.Fatal("empty schedule")
	}
	backend := storagetest.NewMemory()
	p := pair{id: artifact.ID{1}}
	for i := range p.devices {
		p.remotes[i] = &Store{Store: backend, Device: i, Tape: NewTape(tape.Recording.Seed, "objects")}
		p.devices[i] = artifactSimulationApp(t, p.remotes[i])
	}
	loc, err := p.devices[0].ArtifactInit(t.Context(), artifactFixtureURL)
	artifactOK(t, err)
	p.location = loc
	enrollArtifactActor(t, p.devices[0], p.devices[1], loc)
	for round := 0; budget > 0; round++ {
		var pick int
		artifactOK(t, tape.Value("fault", round, func() (any, error) { return scheduler.rng.IntN(16), nil }, &pick))
		if pick < 0 || pick >= 16 {
			t.Fatal("invalid fault")
		}
		budget -= p.race(t, scheduler, round, pick)
	}
	artifactOK(t, tape.Finish())
}

func (p *pair) input(data string) []app.ArtifactInput {
	return []app.ArtifactInput{{ID: p.id, Metadata: artifactMetadata("settings"), Observed: p.base, Source: bytes.NewBufferString(data)}}
}

// Delay the first publish until both devices have read the same base. Interrupt
// either the inline edit's page or its Commit, and retry from the durable outbox.
func (p *pair) race(t *testing.T, s *Scheduler, round, pick int) int {
	t.Helper()
	ctx := t.Context()
	modes := []string{"before", "after", "crash-before", "crash-after"}
	failed := pick % 2
	p.remotes[failed].Arm(Fault{Method: "publish", At: 1 + (pick/2)%2, Mode: modes[pick/4]})
	var commits, contents [2]string
	var jobs []func(*Actor) error
	for i := range p.devices {
		contents[i] = fmt.Sprintf("seed=%d round=%d device=%d", s.Tape.Recording.Seed, round, i)
		jobs = append(jobs, func(a *Actor) error {
			p.remotes[i].Actor = a
			result, err := p.devices[i].ArtifactApply(ctx, p.location, p.input(contents[i]))
			commits[i] = result.Commit
			return err
		})
	}
	before := s.steps
	results, err := s.Run(ctx, jobs)
	artifactOK(t, err)
	for _, remote := range p.remotes {
		remote.Actor = nil
	}
	artifactOK(t, results[1-failed])
	want := ErrOffline
	if pick >= 8 {
		want = ErrCrash
	}
	if !errors.Is(results[failed], want) || p.remotes[failed].faultHits != 1 {
		t.Fatalf("missing injected interruption: %v", results[failed])
	}
	p.remotes[failed].Arm(Fault{})
	old := p.devices[failed]
	restarted := &app.App{DataDir: old.DataDir, Identities: old.Identities, Storage: p.remotes[failed]}
	p.devices[failed] = restarted
	view, err := restarted.ArtifactQuery(ctx, p.location)
	artifactOK(t, err)
	if len(view.Outbox) != 1 {
		t.Fatalf("queued %d edits, want one", len(view.Outbox))
	}
	retried, err := restarted.ArtifactRetry(ctx, p.location, view.Outbox[0])
	artifactOK(t, err)
	commits[failed] = retried.Commit
	p.resolve(t, s.Tape, commits, contents, failed)
	return s.steps - before
}

func (p *pair) resolve(t *testing.T, tape *Tape, commits, contents [2]string, selected int) {
	t.Helper()
	ctx := t.Context()
	want := map[string]string{}
	p.base = nil
	for i, commit := range commits {
		want[commit] = contents[i]
		p.base = append(p.base, artifact.Version{Artifact: p.id, Commit: artifactDigest(t, commit)})
	}
	slices.SortFunc(p.base, artifact.CompareVersions)
	if len(want) != 2 {
		t.Fatal("concurrent writes share an ID")
	}
	for _, device := range p.devices {
		p.check(t, device, want)
	}
	artifactOK(t, tape.Observe("concurrent", selected, contents))
	resolved, err := p.devices[selected].ArtifactApply(ctx, p.location, p.input(contents[selected]))
	artifactOK(t, err)
	p.base = []artifact.Version{{Artifact: p.id, Commit: artifactDigest(t, resolved.Commit)}}
	for _, device := range p.devices {
		p.check(t, device, map[string]string{resolved.Commit: contents[selected]})
	}
	artifactOK(t, tape.Observe("resolved", selected, contents[selected]))
}

func (p *pair) check(t *testing.T, device *app.App, want map[string]string) {
	t.Helper()
	ctx := t.Context()
	view, err := device.ArtifactQuery(ctx, p.location)
	artifactOK(t, err)
	if len(view.Outbox) != 0 || len(view.Artifacts) != 1 {
		t.Fatal("unexpected queued or missing artifact")
	}
	got := map[string]string{}
	candidates := view.Artifacts[0].Candidates
	for _, candidate := range candidates {
		version := artifact.Version{Artifact: p.id, Commit: artifactDigest(t, candidate.Commit)}
		var out bytes.Buffer
		artifactOK(t, device.ArtifactExport(ctx, p.location, version, &out))
		got[candidate.Commit] = out.String()
	}
	if !matchesCandidates(want, got, len(candidates)) {
		t.Fatalf("candidate mismatch: want %v got %v", want, got)
	}
}

func matchesCandidates(want, got map[string]string, count int) bool {
	return count == len(want) && maps.Equal(want, got)
}

func TestOracleMutationExperiments(t *testing.T) {
	t.Parallel()
	want := map[string]string{"A": "first", "B": "second"}
	for _, mutation := range []struct {
		name    string
		version map[string]string
		count   int
	}{
		{"lost", map[string]string{"A": "first"}, 1},
		{"swapped", map[string]string{"A": "second", "B": "first"}, 2},
		{"duplicate", want, 3},
		{"stale", map[string]string{"A": "first", "old": "second"}, 2},
	} {
		if matchesCandidates(want, mutation.version, mutation.count) {
			t.Errorf("undetected %s candidate", mutation.name)
		}
	}
}
