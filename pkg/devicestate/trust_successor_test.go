package devicestate_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/enbu-net/enbu/pkg/clock"
	"github.com/enbu-net/enbu/pkg/devicestate"
	"github.com/enbu-net/enbu/pkg/wsp"
)

// A device that moved A → B → C lets an enbu.toml still naming A catch up
// hop by hop without moving the pin back, and refuses a genesis it never
// recorded.
func TestSucceedCatchesUpWithoutMovingThePinBack(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a, b, c := root("ws", "a"), root("ws", "b"), root("ws", "c")
	tr := devicestate.OpenTrust(t.TempDir(), clock.New())
	if _, err := tr.Pin(ctx, a, "/one/enbu.toml", wsp.PinFirst); err != nil {
		t.Fatal(err)
	}
	if err := tr.Succeed(ctx, a, b.Genesis, "/one/enbu.toml"); err != nil {
		t.Fatal(err)
	}
	if err := tr.Succeed(ctx, b, c.Genesis, "/one/enbu.toml"); err != nil {
		t.Fatal(err)
	}
	var left *wsp.SucceededError
	if err := tr.Check(a, "/two/enbu.toml", wsp.PinFirst); !errors.As(err, &left) || left.Pinned != c {
		t.Fatalf("an enbu.toml naming A: %v", err)
	}
	for r, want := range map[wsp.Root]bool{a: true, b: true, c: false} {
		if got, err := tr.Passed(r); err != nil || got != want {
			t.Fatalf("Passed(%v) = %v, %v", r, got, err)
		}
	}
	if err := tr.Succeed(ctx, a, b.Genesis, "/two/enbu.toml"); err != nil {
		t.Fatalf("catching up from A to B: %v", err)
	}
	if got, _ := tr.Pinned("ws"); got != c {
		t.Fatalf("the pin moved back to %v", got)
	}
	var changed *wsp.TrustRootChangedError
	if err := tr.Succeed(ctx, a, root("ws", "x").Genesis, "/two/enbu.toml"); !errors.As(err, &changed) {
		t.Fatalf("an unrecorded successor of A: %v", err)
	}
}

// A recorded succession answers only for its own workspace: an enbu.toml
// pinned to another workspace still stops.
func TestASuccessionDoesNotOverrideTheRepositoryPin(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a, b, y := root("x", "a"), root("x", "b"), root("y", "y")
	tr := devicestate.OpenTrust(t.TempDir(), clock.New())
	if _, err := tr.Pin(ctx, a, "/x/enbu.toml", wsp.PinFirst); err != nil {
		t.Fatal(err)
	}
	if err := tr.Succeed(ctx, a, b.Genesis, "/x/enbu.toml"); err != nil {
		t.Fatal(err)
	}
	if _, err := tr.Pin(ctx, y, "/y/enbu.toml", wsp.PinFirst); err != nil {
		t.Fatal(err)
	}
	var changed *wsp.TrustRootChangedError
	if err := tr.Check(a, "/y/enbu.toml", wsp.PinFirst); !errors.As(err, &changed) || changed.Pinned != y {
		t.Fatalf("enbu.toml pinned to y now naming x's old genesis: %v", err)
	}
	if err := tr.Succeed(ctx, a, b.Genesis, "/y/enbu.toml"); !errors.As(err, &changed) {
		t.Fatalf("a succession moved y's enbu.toml to x: %v", err)
	}
	if got, _ := tr.Repository("/y/enbu.toml"); got != y {
		t.Fatalf("the repository pin is %v", got)
	}
}

// A chain longer than any bound still counts every genesis this device left.
func TestPassedFollowsTheWholeChain(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	tr := devicestate.OpenTrust(t.TempDir(), clock.New())
	roots := []wsp.Root{root("ws", "g0")}
	if _, err := tr.Pin(ctx, roots[0], "/one/enbu.toml", wsp.PinFirst); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 40; i++ {
		next := root("ws", fmt.Sprintf("g%d", i))
		if err := tr.Succeed(ctx, roots[i-1], next.Genesis, "/one/enbu.toml"); err != nil {
			t.Fatal(err)
		}
		roots = append(roots, next)
	}
	if passed, err := tr.Passed(roots[0]); err != nil || !passed {
		t.Fatalf("Passed(g0) after 40 successions = %v, %v", passed, err)
	}
}
