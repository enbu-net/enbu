package nextwire_test

import (
	"bytes"
	"encoding/hex"
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func TestChangesIndependentCreationAndCanonicalOrder(t *testing.T) {
	t.Parallel()
	var create nextwire.Creation
	copy(create.Anchor.Statement[:], bytes.Repeat([]byte{0x11}, 48))
	copy(create.Anchor.Object[:], bytes.Repeat([]byte{0x12}, 48))
	copy(create.Nonce[:], bytes.Repeat([]byte{0x22}, 16))
	id := nextwire.CreatedArtifactID(create)
	if hex.EncodeToString(id[:]) != "96b9ad8614da1aaedbf388ed62863d41" {
		t.Fatal(id)
	}
	alt := create
	alt.Anchor.Object[0] ^= 1
	if nextwire.CreatedArtifactID(alt) != id {
		t.Fatal("creation confused statement and object")
	}
	ch := &nextwire.ChangesPayload{ObservedAnchor: create.Anchor, Edits: []nextwire.Edit{{Artifact: id, Create: &create, Observed: []nextwire.VersionID{}, Value: nil}}}
	wire, err := nextwire.EncodeChangesPayload(ch, snapshotBudget)
	if err != nil {
		t.Fatal(err)
	}
	ref := "825830" + hex.EncodeToString(create.Anchor.Statement[:]) + "5830" + hex.EncodeToString(create.Anchor.Object[:])
	want := "83" + ref + "f6818550" + hex.EncodeToString(id[:]) + "82" + ref + "50" + hex.EncodeToString(create.Nonce[:]) + "80f6f6"
	if hex.EncodeToString(wire) != want {
		t.Fatalf("got %x want %s", wire, want)
	}
	decoded, err := nextwire.DecodeChangesPayload(wire, snapshotBudget)
	if err != nil || decoded.Edits[0].Create == nil || decoded.Edits[0].Artifact != id {
		t.Fatal(decoded, err)
	}
	// Observed and edit ordering are signed data, not sorted during encode.
	a := nextwire.ArtifactID{2}
	v1 := nextwire.VersionID{Artifact: a, Commit: nextwire.StatementID{2}}
	v2 := nextwire.VersionID{Artifact: a, Commit: nextwire.StatementID{1}}
	edit := nextwire.Edit{Artifact: a, Observed: []nextwire.VersionID{v1, v2}, Base: &v2, Value: snapshotValue(nextwire.MergeText, []byte("x"))}
	ch.Edits = append(ch.Edits, edit)
	wire, err = nextwire.EncodeChangesPayload(ch, snapshotBudget)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err = nextwire.DecodeChangesPayload(wire, snapshotBudget)
	if err != nil || decoded.Edits[0].Artifact != id || decoded.Edits[1].Observed[0] != v1 || decoded.Edits[1].Observed[1] != v2 {
		t.Fatal(decoded, err)
	}
	reencoded, err := nextwire.EncodeChangesPayload(decoded, snapshotBudget)
	if err != nil || !bytes.Equal(reencoded, wire) {
		t.Fatal(err)
	}
}
func TestChangesRejectsDuplicateAndMismatchedReferences(t *testing.T) {
	t.Parallel()
	a := nextwire.ArtifactID{1}
	b := nextwire.ArtifactID{2}
	va := nextwire.VersionID{Artifact: a, Commit: nextwire.StatementID{1}}
	vb := nextwire.VersionID{Artifact: b, Commit: nextwire.StatementID{1}}
	valid := nextwire.Edit{Artifact: a, Observed: []nextwire.VersionID{va}}
	for _, edits := range [][]nextwire.Edit{nil, {}, {valid, valid}, {{Artifact: a, Observed: []nextwire.VersionID{va, va}}}, {{Artifact: a, Observed: []nextwire.VersionID{vb}}}, {{Artifact: a, Observed: []nextwire.VersionID{va}, Base: &vb}}, {{Artifact: a, Observed: []nextwire.VersionID{}, Create: &nextwire.Creation{}}}, {{Artifact: a, Observed: nil}}} {
		if _, err := nextwire.EncodeChangesPayload(&nextwire.ChangesPayload{Edits: edits}, snapshotBudget); !errors.Is(err, artifact.ErrInvalid) {
			t.Fatal(err)
		}
	}
	ch := &nextwire.ChangesPayload{Edits: []nextwire.Edit{valid}}
	wire, err := nextwire.EncodeChangesPayload(ch, snapshotBudget)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := nextwire.DecodeChangesPayload(wire, nextwire.PayloadBudget{MaxBytes: len(wire), MaxItems: 1}); !errors.Is(err, nextwire.ErrPayloadBudget) {
		t.Fatal(err)
	}
	if _, err := nextwire.DecodeChangesPayload([]byte{0xf6}, snapshotBudget); !errors.Is(err, artifact.ErrInvalid) {
		t.Fatal(err)
	}
}
