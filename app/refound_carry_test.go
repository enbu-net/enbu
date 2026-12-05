package app

import (
	"errors"
	"maps"
	"testing"

	"github.com/enbu-net/enbu/pkg/environment"
)

// What a conflict leaves open moves only as its variants: a delta keeps
// those keys at the base, and carries every other change.
func TestCarriedConflictsMoveOnlyAsVariants(t *testing.T) {
	t.Parallel()
	env := &carriedEnv{
		content:  environment.Content{"a": "1", "c": "new"},
		variants: []environment.Content{{"a": "1", "b": "x", "c": "new"}, {"a": "1", "b": "y", "c": "new"}},
	}
	if got := env.open(); !maps.Equal(got, map[string]bool{"b": true}) {
		t.Fatalf("open keys = %v", got)
	}
	base := environment.Content{"a": "1", "b": "old", "c": "was"}
	if got := env.settled(base); !maps.Equal(got, environment.Content{"a": "1", "b": "old", "c": "new"}) {
		t.Fatalf("settled = %v", got)
	}
	there := environment.Content{"a": "changed there", "b": "old", "c": "was"}
	if err := carryDelta(there, base, env.settled(base)); err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(there, environment.Content{"a": "changed there", "b": "old", "c": "new"}) {
		t.Fatalf("after the delta: %v", there)
	}
	if err := carryDelta(there, base, env.settled(base)); !errors.Is(err, errNoChange) {
		t.Fatalf("carrying again: %v", err)
	}
}
