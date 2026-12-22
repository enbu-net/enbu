package perf

import (
	"bytes"
	"context"
	"encoding/hex"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/app/apptest"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

func TestMain(m *testing.M) { os.Exit(apptest.RunInMemory(m.Run)) }

func knob(t *testing.T, name string, def int) int {
	t.Helper()
	v := os.Getenv(name)
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 {
		t.Fatalf("%s=%q is not a positive number", name, v)
	}
	return n
}

type world struct {
	t             *testing.T
	ctx           context.Context
	store         storage.Store
	counter       counter
	members       int
	devices       []*app.App
	loc           app.ArtifactLocation
	report        []result
	budget        time.Duration
	countRequests bool
}

// measure runs op, records how long it took and what it asked of storage,
// and fails the test when it took longer than the budget.
func (w *world) measure(name string, op func() error) {
	w.t.Helper()
	before := w.counter.snapshot()
	start := time.Now()
	err := op()
	took := time.Since(start)
	res := result{Name: name, Members: w.members, Took: took, Usage: w.counter.snapshot().since(before)}
	w.report = append(w.report, res)
	w.t.Logf("%-44s %4d members %10v %6d requests %5d rounds (~%v remote) %9s up %9s down", name, res.Members, took.Round(time.Millisecond), res.Usage.Requests,
		res.Usage.Rounds, res.Usage.remote().Round(time.Millisecond), human(res.Usage.Up), human(res.Usage.Down))
	if err != nil {
		w.t.Fatalf("%s: %v", name, err)
	}
	if b, over := overBudget(res); over && w.countRequests {
		w.t.Errorf("%s made %d storage requests, more than its budget of %d (test/perf/budget.go)", name, res.Usage.Requests, b)
	}
	if took > w.budget {
		w.t.Errorf("%s took %v, more than the %v budget", name, took.Round(time.Millisecond), w.budget)
	}
}

func human(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1fMiB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1fKiB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%dB", n)
	}
}

func TestWorkspaceAtScale(t *testing.T) { //nolint:paralleltest // measures the time of each operation
	members := knob(t, "ENBU_PERF_MEMBERS", defaultMembers)
	writers := knob(t, "ENBU_PERF_WRITERS", defaultWriters)
	if members < 2 || members > 4095 || writers > members || writers < 2 {
		t.Fatal("require 2 <= writers <= members <= 4095")
	}
	budget := 2 * time.Minute
	if v := os.Getenv("ENBU_PERF_BUDGET"); v != "" {
		var err error
		budget, err = time.ParseDuration(v)
		if err != nil {
			t.Fatal(err)
		}
	}
	m := &meter{Store: storagetest.NewMemory()}
	w := &world{t: t, ctx: t.Context(), members: members, store: m, counter: m, budget: budget, countRequests: writers == defaultWriters}
	t.Cleanup(func() {
		if missing := unmeasured(w.report); !t.Failed() && len(missing) > 0 {
			t.Errorf("missing measurements: %v", missing)
		}
		w.writeReport(members, writers)
	})
	w.initialize(writers)
	latest := w.admit()
	w.race(writers)
	w.measure("remove a member", func() error {
		_, err := w.devices[0].ArtifactRemoveMember(w.ctx, w.loc, latest)
		return err
	})
	if _, err := w.devices[len(w.devices)-1].ArtifactQuery(w.ctx, w.loc); err == nil {
		t.Fatal("removed member can read")
	}
}

func (w *world) admit() artifact.Digest {
	var id artifact.Digest
	latest := w.devices[len(w.devices)-1]
	request, err := latest.ArtifactEnroll(w.ctx, w.loc)
	if err != nil {
		w.t.Fatal(err)
	}
	if n, err := hex.Decode(id[:], []byte(request.Device)); err != nil || n != len(id) {
		w.t.Fatal("invalid enrollment")
	}
	w.measure("admit the newest device", func() error {
		_, err := w.devices[0].ArtifactAdmit(w.ctx, w.loc, request.Request, id)
		return err
	})
	return id
}

// Disjoint devices edit one Artifact from the same empty base. Serial network
// delivery gives the same independent heads without timing-dependent overlap.
func (w *world) race(writers int) {
	id := artifact.ID{1}
	meta := artifact.Metadata{Name: "settings", Mode: artifact.Opaque, MediaType: "text/plain", Tags: []string{}, Annotations: map[string]string{}}
	var candidates []artifact.Version
	for i := range writers {
		input := app.ArtifactInput{ID: id, Metadata: meta, Source: strings.NewReader(fmt.Sprintf("writer %d", i))}
		v := artifact.Version{Artifact: id}
		w.measure("write from the same base", func() error {
			result, err := w.devices[i].ArtifactApply(w.ctx, w.loc, []app.ArtifactInput{input})
			if err != nil {
				return err
			}
			_, err = hex.Decode(v.Commit[:], []byte(result.Commit))
			return err
		})
		candidates = append(candidates, v)
	}
	first := w.devices[0]
	admin := &app.App{DataDir: first.DataDir, Identities: first.Identities, Storage: w.store}
	w.measure("read in a new process", func() error {
		view, err := admin.ArtifactQuery(w.ctx, w.loc)
		if err == nil && (len(view.Artifacts) != 1 || len(view.Artifacts[0].Candidates) != writers) {
			return fmt.Errorf("expected %d candidates", writers)
		}
		return err
	})
	var b bytes.Buffer
	w.measure("export one candidate", func() error {
		return admin.ArtifactExport(w.ctx, w.loc, candidates[0], &b)
	})
	if b.String() != "writer 0" {
		w.t.Fatal("wrong candidate exported")
	}
	slices.SortFunc(candidates, artifact.CompareVersions)
	w.measure("resolve all candidates", func() error {
		input := app.ArtifactInput{ID: id, Metadata: meta, Source: &b, Observed: candidates}
		_, err := admin.ArtifactApply(w.ctx, w.loc, []app.ArtifactInput{input})
		return err
	})
	view, err := w.devices[1].ArtifactQuery(w.ctx, w.loc)
	if err != nil || len(view.Artifacts) != 1 || len(view.Artifacts[0].Candidates) != 1 {
		w.t.Fatal("resolution did not converge", err)
	}
}

func (w *world) writeReport(members, writers int) {
	var b strings.Builder
	fmt.Fprintf(&b, "### Artifact workspace with %d members and %d writers\n\n", members, writers)
	b.WriteString("| Operation | Members | Time | Storage requests | Uploaded | Downloaded |\n|---|---:|---:|---:|---:|---:|\n")
	for _, r := range w.report {
		fmt.Fprintf(&b, "| %s | %d | %v | %d | %s | %s |\n", r.Name, r.Members, r.Took.Round(time.Millisecond), r.Usage.Requests, human(r.Usage.Up), human(r.Usage.Down))
	}
	b.WriteString("\n")
	w.appendReport(b.String())
}

// appendReport adds a Markdown section to ENBU_PERF_REPORT, if set.
func (w *world) appendReport(section string) {
	path := os.Getenv("ENBU_PERF_REPORT")
	if path == "" {
		return
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		w.t.Errorf("report: %v", err)
		return
	}
	defer func() { _ = f.Close() }()
	if _, err := f.WriteString(section); err != nil {
		w.t.Errorf("report: %v", err)
	}
}
