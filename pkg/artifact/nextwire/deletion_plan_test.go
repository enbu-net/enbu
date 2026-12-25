package nextwire_test

import (
	"bytes"
	"encoding/hex"
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func TestDeletionPlanExactObjectOrderAndBudget(t *testing.T) {
	t.Parallel()
	a, b := nextwire.ObjectID{2}, nextwire.ObjectID{1}
	ids := []nextwire.ObjectID{a, b}
	wire, err := nextwire.EncodeDeletionPlan(ids, snapshotBudget)
	if err != nil {
		t.Fatal(err)
	}
	want := "825820" + hex.EncodeToString(a[:]) + "5820" + hex.EncodeToString(b[:])
	if hex.EncodeToString(wire) != want {
		t.Fatalf("got %x want %s", wire, want)
	}
	decoded, err := nextwire.DecodeDeletionPlan(wire, snapshotBudget)
	if err != nil || len(decoded) != 2 || decoded[0] != a || decoded[1] != b {
		t.Fatal(decoded, err)
	}
	if _, err := nextwire.EncodeDeletionPlan([]nextwire.ObjectID{a, a}, snapshotBudget); !errors.Is(err, artifact.ErrInvalid) {
		t.Fatal(err)
	}
	raw, err := artifact.EncodeBounded([]nextwire.ObjectID{a, a}, snapshotBudget.MaxBytes)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := nextwire.DecodeDeletionPlan(raw, snapshotBudget); !errors.Is(err, artifact.ErrInvalid) {
		t.Fatal(err)
	}
	if _, err := nextwire.DecodeDeletionPlan(wire, nextwire.PayloadBudget{MaxBytes: len(wire), MaxItems: 1}); !errors.Is(err, nextwire.ErrPayloadBudget) {
		t.Fatal(err)
	}
	if empty, err := nextwire.EncodeDeletionPlan([]nextwire.ObjectID{}, snapshotBudget); err != nil || !bytes.Equal(empty, []byte{0x80}) {
		t.Fatal(empty, err)
	}
}
