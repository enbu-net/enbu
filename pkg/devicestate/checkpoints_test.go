package devicestate

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/enbu-net/enbu/pkg/clock"
	"github.com/enbu-net/enbu/pkg/wsp"
	digest "github.com/opencontainers/go-digest"
)

const resource = "secrets/dev"

func d(s string) digest.Digest { return digest.SHA384.FromString(s) }

func TestCheckpointFilesAreSeparatePerWorkspaceAndGenesis(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	a := OpenCheckpoints(dir, "workspace", d("genesis-a"), clock.New())
	b := OpenCheckpoints(dir, "workspace", d("genesis-b"), clock.New())
	if err := acceptView(a, stateView(map[string][]string{"x": nil})); err != nil {
		t.Fatal(err)
	}
	if got, _ := b.State(resource); got != nil {
		t.Fatalf("another genesis shares the checkpoint: %v", got)
	}
}

func TestCorruptAndOldCheckpointFiles(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cps := OpenCheckpoints(dir, "workspace", d("genesis"), clock.New())
	if err := os.WriteFile(cps.path, []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := cps.Control(); err == nil {
		t.Fatal("corrupt checkpoint accepted")
	}
	if err := os.WriteFile(cps.path, []byte(`{"version":99}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := cps.Control(); err == nil {
		t.Fatal("unsupported future version accepted")
	}
	// A file of the old single-digest format carries nothing over and starts empty.
	if err := os.WriteFile(cps.path, []byte(`{"version":1,"control":{"generation":3,"digest":"x"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := cps.Control(); err != nil || got != nil {
		t.Fatalf("old format: %v %v", got, err)
	}
	if filepath.Dir(cps.path) != dir {
		t.Fatal("checkpoint escaped its directory")
	}
}

func TestConcurrentAcceptsKeepTheNewestView(t *testing.T) {
	t.Parallel()
	cps := OpenCheckpoints(t.TempDir(), "workspace", d("genesis"), clock.New())
	other := OpenCheckpoints(filepath.Dir(cps.path), "workspace", d("genesis"), clock.New())
	views := []*wsp.Graph{
		stateView(map[string][]string{"r": nil}),
		stateView(map[string][]string{"r": nil, "a": {"r"}}),
		stateView(map[string][]string{"r": nil, "a": {"r"}, "b": {"a"}}),
	}
	var wg sync.WaitGroup
	for i, v := range views {
		wg.Go(func() {
			c := cps
			if i%2 == 1 {
				c = other
			}
			_ = acceptView(c, v) // older views may be rejected once a newer one is in
		})
	}
	wg.Wait()
	got, err := cps.State(resource)
	if err != nil || len(got) != 1 {
		t.Fatalf("heads = %v %v", got, err)
	}
	// Whatever won, the checkpoint never holds something a later view must lose.
	if err := cps.CheckStates(resource, views[2], nil); err != nil {
		t.Fatalf("newest view rejected: %v", err)
	}
}

func TestAcceptanceEpochPersistsAndAdvancesWithoutChangingHeads(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cps := OpenCheckpoints(dir, "workspace", d("genesis"), clock.New())
	view := stateView(map[string][]string{"head": nil})
	for _, epoch := range []digest.Digest{d("before-removal"), d("after-readmission")} {
		if err := cps.AcceptStates(context.Background(), resource, view, nil, []digest.Digest{d("head")}, epoch); err != nil {
			t.Fatal(err)
		}
		fresh := OpenCheckpoints(dir, "workspace", d("genesis"), clock.New())
		got, err := fresh.Accepted(resource)
		if err != nil || got.Control != epoch || len(got.Heads) != 1 || got.Heads[0] != d("head") {
			t.Fatalf("acceptance not persisted: %+v %v", got, err)
		}
	}
}

// stateView builds a revision graph from names and the parents they list.
func stateView(edges map[string][]string) *wsp.Graph {
	g := wsp.NewGraph()
	for name, parents := range edges {
		var ps []digest.Digest
		for _, p := range parents {
			ps = append(ps, d(p))
		}
		g.Add(d(name), ps)
	}
	return g
}

func acceptView(c *Checkpoints, g *wsp.Graph) error {
	return c.AcceptStates(context.Background(), resource, g, nil, g.Heads(), d("control"))
}
