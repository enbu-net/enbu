package nextwire_test

import (
	"bytes"
	"encoding/hex"
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func TestCoverageDeltaIndependentVector(t *testing.T) {
	t.Parallel()
	var a, b nextwire.StatementID
	copy(a[:], bytes.Repeat([]byte{1}, 32))
	copy(b[:], bytes.Repeat([]byte{2}, 32))
	d := &nextwire.CoverageDelta{Covered: []nextwire.StatementID{a}, Handles: []nextwire.StatementID{b}}
	wire, err := nextwire.EncodeCoverageDelta(d, nextwire.PayloadBudget{MaxBytes: rosterLimit, MaxItems: 5000})
	if err != nil {
		t.Fatal(err)
	}
	want := "82815820" + hex.EncodeToString(a[:]) + "815820" + hex.EncodeToString(b[:])
	if hex.EncodeToString(wire) != want {
		t.Fatalf("got %x want %s", wire, want)
	}
	got, err := nextwire.DecodeCoverageDelta(wire, nextwire.PayloadBudget{MaxBytes: len(wire), MaxItems: 5000})
	if err != nil || !got.ContainsCovered(a) || got.ContainsHandled(a) || !got.ContainsHandled(b) || got.ContainsCovered(b) {
		t.Fatal(got, err)
	}
	if _, err := nextwire.DecodeCoverageDelta(wire, nextwire.PayloadBudget{MaxBytes: len(wire) - 1, MaxItems: 5000}); !errors.Is(err, nextwire.ErrPayloadBudget) {
		t.Fatal(err)
	}
}
func TestCoverageDeltaStrictSetsAndLimits(t *testing.T) {
	t.Parallel()
	a, b := nextwire.StatementID{1}, nextwire.StatementID{2}
	empty := []nextwire.StatementID{}
	for _, d := range []*nextwire.CoverageDelta{{Covered: nil, Handles: empty}, {Covered: empty, Handles: nil}, {Covered: []nextwire.StatementID{a, a}, Handles: empty}, {Covered: []nextwire.StatementID{b, a}, Handles: empty}, {Covered: empty, Handles: []nextwire.StatementID{a, a}}, {Covered: []nextwire.StatementID{a}, Handles: []nextwire.StatementID{a}}} {
		if _, err := nextwire.EncodeCoverageDelta(d, nextwire.PayloadBudget{MaxBytes: rosterLimit, MaxItems: 5000}); !errors.Is(err, artifact.ErrInvalid) {
			t.Fatal(err)
		}
		raw, err := artifact.EncodeBounded(d, rosterLimit)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := nextwire.DecodeCoverageDelta(raw, nextwire.PayloadBudget{MaxBytes: rosterLimit, MaxItems: 5000}); !errors.Is(err, artifact.ErrInvalid) {
			t.Fatal(err)
		}
	}
	d := &nextwire.CoverageDelta{Covered: empty, Handles: empty}
	wire, err := nextwire.EncodeCoverageDelta(d, nextwire.PayloadBudget{MaxBytes: 3, MaxItems: 5000})
	if err != nil || !bytes.Equal(wire, []byte{0x82, 0x80, 0x80}) {
		t.Fatal(wire, err)
	}
	if _, err := nextwire.DecodeCoverageDelta([]byte{0x82, 0x98, 0, 0x80}, nextwire.PayloadBudget{MaxBytes: rosterLimit, MaxItems: 5000}); !errors.Is(err, artifact.ErrInvalid) {
		t.Fatal(err)
	}
	ids := make([]nextwire.StatementID, 4097)
	for i := range ids {
		ids[i][0], ids[i][1] = byte(i>>8), byte(i)
	}
	for _, n := range []int{4096, 4097} {
		d.Covered = ids[:n]
		wire, err = nextwire.EncodeCoverageDelta(d, nextwire.PayloadBudget{MaxBytes: rosterLimit, MaxItems: n})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := nextwire.DecodeCoverageDelta(wire, nextwire.PayloadBudget{MaxBytes: rosterLimit, MaxItems: n}); err != nil {
			t.Fatal(err)
		}
		if _, err := nextwire.DecodeCoverageDelta(wire, nextwire.PayloadBudget{MaxBytes: rosterLimit, MaxItems: n - 1}); !errors.Is(err, nextwire.ErrPayloadBudget) {
			t.Fatal(err)
		}
	}
	// A hostile claimed length cannot drive a giant allocation. The decoder
	// limits it before array allocation; budget outcome does not quarantine.
	raw := []byte{0x82, 0x9a, 0x7f, 0xff, 0xff, 0xff, 0x80}
	if _, err := nextwire.DecodeCoverageDelta(raw, nextwire.PayloadBudget{MaxBytes: len(raw), MaxItems: 5000}); !errors.Is(err, nextwire.ErrPayloadBudget) {
		t.Fatal(err)
	}
}
