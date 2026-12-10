package wsp

import (
	"errors"
	"testing"

	digest "github.com/opencontainers/go-digest"
)

// stateView builds a view from revision names and the parents they list.
func stateView(edges map[string][]string) *StateView {
	g := NewGraph()
	for name, parents := range edges {
		var ps []digest.Digest
		for _, p := range parents {
			ps = append(ps, d(p))
		}
		g.Add(d(name), ps)
	}
	sv := &StateView{Graph: g, States: map[digest.Digest]*VerifiedState{}}
	for _, h := range g.Heads() {
		sv.Heads = append(sv.Heads, &VerifiedState{Digest: h})
	}
	return sv
}

func TestStateCheckpointRejectsAViewThatLostAnAcceptedHead(t *testing.T) {
	t.Parallel()
	cps := &Checkpoint{}
	if err := cps.CheckStates(testResource, stateView(map[string][]string{"a": nil}).Graph, nil); err != nil {
		t.Fatalf("nothing accepted yet: %v", err)
	}
	// Two writers raced: a and b are both heads, both accepted.
	if err := acceptView(cps, stateView(map[string][]string{"root": nil, "a": {"root"}, "b": {"root"}})); err != nil {
		t.Fatal(err)
	}
	// Storage later shows only a: b vanished.
	if err := cps.CheckStates(testResource, stateView(map[string][]string{"root": nil, "a": {"root"}}).Graph, nil); !errors.Is(err, ErrRollback) {
		t.Fatalf("lost head: %v", err)
	}
	// A merge of a and b contains both as ancestors, so it is progress.
	merged := stateView(map[string][]string{"root": nil, "a": {"root"}, "b": {"root"}, "m": {"a", "b"}})
	if err := cps.CheckStates(testResource, merged.Graph, nil); err != nil {
		t.Fatalf("merge after fork: %v", err)
	}
	if err := acceptView(cps, merged); err != nil {
		t.Fatal(err)
	}
	if got := cps.States[testResource].Heads; len(got) != 1 || got[0] != d("m") {
		t.Fatalf("accepted heads = %v", got)
	}
	// Going back to the pre-merge fork is now a rollback too: m is gone.
	if err := acceptView(cps, stateView(map[string][]string{"root": nil, "a": {"root"}, "b": {"root"}})); !errors.Is(err, ErrRollback) {
		t.Fatalf("accepting an older view: %v", err)
	}
	// Resources have separate checkpoints.
	if err := cps.CheckStates("secrets/prod", stateView(map[string][]string{"x": nil}).Graph, nil); err != nil {
		t.Fatalf("other resource: %v", err)
	}
}

func controlView(names ...string) *ControlView {
	v := &ControlView{verified: map[digest.Digest]*Verified{}}
	for _, n := range names {
		x := &Verified{Digest: d(n)}
		v.verified[x.Digest] = x
		v.Heads = append(v.Heads, x)
	}
	sortVerified(v.Heads)
	return v
}

func TestControlCheckpointNeverMovesBack(t *testing.T) {
	t.Parallel()
	cps := &Checkpoint{}
	if err := acceptControl(cps, controlView("g1")); err != nil {
		t.Fatal(err)
	}
	// A view that no longer holds g1 is a rollback.
	if err := acceptControl(cps, controlView("other")); !errors.Is(err, ErrRollback) {
		t.Fatalf("control view without the accepted head: %v", err)
	}
	// A newer view that still holds g1 advances the checkpoint.
	newer := controlView("g1", "g2")
	newer.Heads = newer.Heads[:0]
	newer.Heads = append(newer.Heads, newer.verified[d("g2")])
	if err := acceptControl(cps, newer); err != nil {
		t.Fatal(err)
	}
	if got := cps.Control; len(got) != 1 || got[0] != d("g2") {
		t.Fatalf("accepted control heads = %v", got)
	}
	if err := acceptControl(cps, controlView("g1")); !errors.Is(err, ErrRollback) {
		t.Fatalf("older control view: %v", err)
	}
}

func acceptView(c *Checkpoint, sv *StateView) error {
	heads := make([]digest.Digest, len(sv.Heads))
	for i, h := range sv.Heads {
		heads[i] = h.Digest
	}
	_, err := c.AcceptStates(testResource, sv.Graph, nil, heads, d("control"))
	return err
}

func acceptControl(c *Checkpoint, v *ControlView) error {
	heads := make([]digest.Digest, len(v.Heads))
	for i, h := range v.Heads {
		heads[i] = h.Digest
	}
	_, err := c.AcceptControl(heads, func(d digest.Digest) bool { _, ok := v.Get(d); return ok })
	return err
}

// Bytes of another format, or of none, are no Checkpoint; an older format
// carries nothing over.
func TestParseCheckpoint(t *testing.T) {
	t.Parallel()
	for _, b := range []string{"not json", `{"version":99}`, `{"version":0}`} {
		if _, err := ParseCheckpoint([]byte(b)); !errors.Is(err, ErrCorruptCheckpoint) {
			t.Errorf("ParseCheckpoint(%s) = %v", b, err)
		}
	}
	if cp, err := ParseCheckpoint([]byte(`{"version":1,"control":{"generation":3,"digest":"x"}}`)); err != nil || cp.Control != nil {
		t.Fatalf("old format: %v %v", cp, err)
	}
	cp := Checkpoint{Version: CheckpointVersion, Control: []digest.Digest{d("c")}, States: map[string]StateAcceptance{testResource: {Heads: []digest.Digest{d("h")}, Control: d("c")}}}
	if got, err := ParseCheckpoint(cp.Encode()); err != nil || got.Control[0] != d("c") || got.States[testResource].Heads[0] != d("h") {
		t.Fatalf("round trip: %+v %v", got, err)
	}
}
