package perf

import (
	"encoding/hex"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/app/apptest"
	"github.com/enbu-net/enbu/pkg/artifact"
)

// series is one everyday operation measured after each membership change.
type series struct {
	name string
	runs []usage
}

func (s *series) add(u usage) { s.runs = append(s.runs, u) }

// TestHistoryGrowth admits devices one by one through a registry over a
// modeled network, the way a team actually grows, and checks that the
// everyday operations stay as cheap after the last admission as after the
// first: their requests and round trips must not grow with history. A
// device that synced before the first admission returns at the end.
func TestHistoryGrowth(t *testing.T) { //nolint:paralleltest // measures time
	net := networkProfile(t)
	base := knob(t, "ENBU_PERF_BASE", defaultMembers)
	changes := knob(t, "ENBU_PERF_CHANGES", 12)
	store, l := registryOverLink(t, net)
	w := &world{t: t, ctx: t.Context(), members: base + 1, store: store, counter: l, budget: time.Hour}
	t.Cleanup(func() { w.writeGrowthReport(net, base, changes) })
	// The genesis holds base members, the first three of them the devices
	// used here; the fourth device of initialize is never admitted.
	w.initialize(4)
	w.members = base
	admin, writer, sleeper := w.devices[0], w.devices[1], w.devices[2]
	w.measure("sleeper reads once", func() error { _, err := sleeper.ArtifactQuery(w.ctx, w.loc); return err })
	admits, writes, reads := &series{name: "admit"}, &series{name: "write"}, &series{name: "read"}
	meta := artifact.Metadata{Name: "settings", Mode: artifact.Opaque, MediaType: "text/plain", Tags: []string{}, Annotations: map[string]string{}}
	var observed []artifact.Version // each write replaces the previous one
	for i := range changes {
		request, id := w.enroll()
		w.members++
		admits.add(w.timed(fmt.Sprintf("admit change %d", i+1), func() error {
			_, err := admin.ArtifactAdmit(w.ctx, w.loc, request, id)
			return err
		}))
		input := app.ArtifactInput{ID: artifact.ID{1}, Metadata: meta, Source: strings.NewReader(fmt.Sprint(i)), Observed: observed}
		writes.add(w.timed(fmt.Sprintf("write after change %d", i+1), func() error {
			result, err := writer.ArtifactApply(w.ctx, w.loc, []app.ArtifactInput{input})
			if err != nil {
				return err
			}
			v := artifact.Version{Artifact: artifact.ID{1}}
			_, err = hex.Decode(v.Commit[:], []byte(result.Commit))
			observed = []artifact.Version{v}
			return err
		}))
		reads.add(w.timed(fmt.Sprintf("read after change %d", i+1), func() error {
			_, err := admin.ArtifactQuery(w.ctx, w.loc)
			return err
		}))
	}
	w.measure(fmt.Sprintf("sleeper returns after %d changes", changes), func() error {
		_, err := sleeper.ArtifactQuery(w.ctx, w.loc)
		return err
	})
	for _, s := range []*series{admits, writes, reads} {
		s.check(t)
	}
}

// enroll prepares a new device's request outside any measurement.
func (w *world) enroll() ([]byte, artifact.Digest) {
	w.t.Helper()
	d := &app.App{Identities: &apptest.Identities{}, DataDir: w.t.TempDir(), Storage: w.store}
	req, err := d.ArtifactEnroll(w.ctx, w.loc)
	requireOK(w.t, err)
	var id artifact.Digest
	if n, err := hex.Decode(id[:], []byte(req.Device)); err != nil || n != len(id) {
		w.t.Fatal("invalid enrollment")
	}
	return req.Request, id
}

// timed is measure returning the usage of the operation.
func (w *world) timed(name string, op func() error) usage {
	w.measure(name, op)
	return w.report[len(w.report)-1].Usage
}

// growthSlack is what an operation may add between the first and the last
// change, on top of a quarter of its first cost: the admission's Inventory
// still carries every receipt, so it gains an object every few dozen
// changes (spec/next replaces it). One request per change in between fails.
const growthSlack = 4

// check fails when the last run asked for more requests or round trips
// than the first one plus a quarter plus the slack.
func (s *series) check(t *testing.T) {
	t.Helper()
	if len(s.runs) < 2 {
		return
	}
	first, last := s.runs[0], s.runs[len(s.runs)-1]
	if last.Requests > allowed(first.Requests) || last.Rounds > allowed(first.Rounds) {
		t.Errorf("%s grows with history: %d requests in %d rounds after the first change, %d in %d after change %d",
			s.name, first.Requests, first.Rounds, last.Requests, last.Rounds, len(s.runs))
	}
}

func (w *world) writeGrowthReport(net profile, base, changes int) {
	var b strings.Builder
	fmt.Fprintf(&b, "### %d sequential admissions after %d members, OCI registry over the %s network (%v round trip)\n\n", changes, base, net.Name, net.RTT)
	b.WriteString("| Operation | Members | Time here | Requests | Rounds | Network | Uploaded | Downloaded |\n|---|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, r := range w.report {
		fmt.Fprintf(&b, "| %s | %d | %v | %d | %d | %v | %s | %s |\n", r.Name, r.Members, r.Took.Round(time.Millisecond), r.Usage.Requests, r.Usage.Rounds,
			r.Usage.Network.Round(time.Millisecond), human(r.Usage.Up), human(r.Usage.Down))
	}
	b.WriteString("\n")
	w.appendReport(b.String())
}

func allowed(first int64) int64 { return first + first/4 + growthSlack }
