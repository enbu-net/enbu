package nextwire_test

import (
	"bytes"
	"encoding/hex"
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

var snapshotBudget = nextwire.PayloadBudget{MaxBytes: 8 << 20, MaxItems: 10000}

func snapshotValue(kind nextwire.MergeKind, data []byte) *nextwire.ArtifactValue {
	return &nextwire.ArtifactValue{Metadata: nextwire.Metadata{Name: "x", MediaType: "", Merge: kind, Tags: []string{}, Annotations: map[string]string{}}, Material: nextwire.ArtifactMaterial{Inline: data}}
}
func snapshotCandidate(a, c byte, v *nextwire.ArtifactValue) nextwire.SnapshotCandidate {
	return nextwire.SnapshotCandidate{Version: nextwire.VersionID{Artifact: nextwire.ArtifactID{a}, Commit: nextwire.StatementID{c}}, Value: v, Author: nextwire.DeviceID{9}}
}
func TestSnapshotIndependentWireAndEmptyInline(t *testing.T) {
	t.Parallel()
	v := snapshotCandidate(1, 2, snapshotValue(nextwire.MergeOpaque, []byte{}))
	wire, err := nextwire.EncodeSnapshot([]nextwire.SnapshotCandidate{v}, snapshotBudget)
	if err != nil {
		t.Fatal(err)
	}
	want := "8184825830" + hex.EncodeToString(v.Version.Commit[:]) + "50" + hex.EncodeToString(v.Version.Artifact[:]) + "8285617860666f706171756580a08200405830" + hex.EncodeToString(v.Author[:]) + "f6"
	if hex.EncodeToString(wire) != want {
		t.Fatalf("got %x want %s", wire, want)
	}
	decoded, err := nextwire.DecodeSnapshot(wire, snapshotBudget)
	if err != nil || len(decoded) != 1 || decoded[0].Value == nil || decoded[0].Value.Material.Inline == nil || len(decoded[0].Value.Material.Inline) != 0 {
		t.Fatal(decoded, err)
	}
	b, err := nextwire.EncodeSnapshot(decoded, snapshotBudget)
	if err != nil || !bytes.Equal(b, wire) {
		t.Fatal(b, err)
	}
}
func TestSnapshotConcurrentCandidatesSortedAndMergeBase(t *testing.T) {
	t.Parallel()
	a := snapshotCandidate(1, 1, snapshotValue(nextwire.MergeText, []byte("a")))
	b := snapshotCandidate(1, 2, nil)
	c := snapshotCandidate(2, 1, snapshotValue(nextwire.MergeText, []byte("b")))
	c.Previous = &nextwire.PreviousCandidate{Version: nextwire.VersionID{Commit: nextwire.StatementID{8}, Artifact: c.Version.Artifact}, Value: *snapshotValue(nextwire.MergeText, []byte("base"))}
	wire, err := nextwire.EncodeSnapshot([]nextwire.SnapshotCandidate{a, b, c}, snapshotBudget)
	if err != nil {
		t.Fatal(err)
	}
	out, err := nextwire.DecodeSnapshot(wire, snapshotBudget)
	if err != nil || len(out) != 3 || out[1].Value != nil || out[2].Previous == nil || !bytes.Equal(out[2].Previous.Value.Material.Inline, []byte("base")) {
		t.Fatal(out, err)
	}
	for _, bad := range [][]nextwire.SnapshotCandidate{{b, a}, {a, a}, {c, a}} {
		if _, err := nextwire.EncodeSnapshot(bad, snapshotBudget); !errors.Is(err, artifact.ErrInvalid) {
			t.Fatal(err)
		}
	}
	c.Previous.Version.Artifact = nextwire.ArtifactID{3}
	if _, err := nextwire.EncodeSnapshot([]nextwire.SnapshotCandidate{c}, snapshotBudget); !errors.Is(err, artifact.ErrInvalid) {
		t.Fatal(err)
	}
}
func TestSnapshotMaterialChunkShapeAndReuse(t *testing.T) {
	t.Parallel()
	v := snapshotValue(nextwire.MergeOpaque, nil)
	x := nextwire.ObjectID{1}
	y := nextwire.ObjectID{2}
	v.Material.Blob = &nextwire.BlobMaterial{Size: 2 * nextwire.MaterialChunkBytes, DEK: []byte{1}, Chunks: []nextwire.ObjectID{x, x}}
	c := snapshotCandidate(1, 1, v)
	wire, err := nextwire.EncodeSnapshot([]nextwire.SnapshotCandidate{c}, snapshotBudget)
	if err != nil {
		t.Fatal(err)
	}
	out, err := nextwire.DecodeSnapshot(wire, snapshotBudget)
	if err != nil || out[0].Value.Material.Blob == nil || out[0].Value.Material.Blob.Chunks[0] != out[0].Value.Material.Blob.Chunks[1] {
		t.Fatal(out, err)
	}
	v.Material.Blob.Size = nextwire.MaterialChunkBytes + 1
	if _, err := nextwire.EncodeSnapshot([]nextwire.SnapshotCandidate{c}, snapshotBudget); !errors.Is(err, artifact.ErrInvalid) {
		t.Fatal("same digest would need two inconsistent lengths", err)
	}
	v.Material.Blob.Chunks[1] = y
	if _, err := nextwire.EncodeSnapshot([]nextwire.SnapshotCandidate{c}, snapshotBudget); err != nil {
		t.Fatal(err)
	}
	v.Material.Blob.Size = ^uint64(0)
	if _, err := nextwire.EncodeSnapshot([]nextwire.SnapshotCandidate{c}, snapshotBudget); !errors.Is(err, artifact.ErrInvalid) {
		t.Fatal("overflow size", err)
	}
	v.Material.Blob.Size = 0
	if _, err := nextwire.EncodeSnapshot([]nextwire.SnapshotCandidate{c}, snapshotBudget); !errors.Is(err, artifact.ErrInvalid) {
		t.Fatal("empty blob", err)
	}
	v.Material.Blob = nil
	if _, err := nextwire.EncodeSnapshot([]nextwire.SnapshotCandidate{c}, snapshotBudget); !errors.Is(err, artifact.ErrInvalid) {
		t.Fatal("nil union", err)
	}
}
func TestSnapshotWorkBudgetNotProtocolCap(t *testing.T) {
	t.Parallel()
	cs := make([]nextwire.SnapshotCandidate, 4097)
	for i := range cs {
		cs[i].Version.Artifact[0] = byte(i >> 8)
		cs[i].Version.Artifact[1] = byte(i)
	}
	wire, err := nextwire.EncodeSnapshot(cs, snapshotBudget)
	if err != nil {
		t.Fatal(err)
	}
	out, err := nextwire.DecodeSnapshot(wire, snapshotBudget)
	if err != nil || len(out) != len(cs) {
		t.Fatal(len(out), err)
	}
	if _, err := nextwire.DecodeSnapshot(wire, nextwire.PayloadBudget{MaxBytes: len(wire), MaxItems: 4096}); !errors.Is(err, nextwire.ErrPayloadBudget) {
		t.Fatal(err)
	}
	if _, err := nextwire.DecodeSnapshot(wire, nextwire.PayloadBudget{MaxBytes: len(wire) - 1, MaxItems: 10000}); !errors.Is(err, nextwire.ErrPayloadBudget) {
		t.Fatal(err)
	}
	if _, err := nextwire.DecodeSnapshot([]byte{0x9a, 0x7f, 0xff, 0xff, 0xff}, snapshotBudget); !errors.Is(err, nextwire.ErrPayloadBudget) {
		t.Fatal(err)
	}
}

func TestSnapshotAuditIndependentDigestAndRekey(t *testing.T) {
	t.Parallel()
	v := snapshotValue(nextwire.MergeOpaque, nil)
	var digest artifact.Digest
	copy(digest[:], bytes.Repeat([]byte{0xab}, 48))
	v.Material.Blob = &nextwire.BlobMaterial{Size: 2 * nextwire.MaterialChunkBytes, SHA384: digest, DEK: []byte{1}, Chunks: []nextwire.ObjectID{{1}, {2}}}
	c := snapshotCandidate(1, 2, v)
	cs := []nextwire.SnapshotCandidate{c}
	view, err := nextwire.SnapshotAuditView(cs, snapshotBudget)
	if err != nil {
		t.Fatal(err)
	}
	wantView := "8184825830" + hex.EncodeToString(c.Version.Commit[:]) + "50" + hex.EncodeToString(c.Version.Artifact[:]) + "8285617860666f706171756580a0821a008000005830" + hex.EncodeToString(digest[:]) + "5830" + hex.EncodeToString(c.Author[:]) + "f6"
	if hex.EncodeToString(view) != wantView {
		t.Fatalf("got %x want %s", view, wantView)
	}
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i)
	}
	scope := nextwire.ScopeID{1}
	d, err := nextwire.SuppliedSnapshotDigest(cs, scope, key, snapshotBudget)
	if err != nil || hex.EncodeToString(d[:]) != "4bef9055dda74cfb43ed61a22315ef6f4faaf3de26056e7edb002e5bce1b2a23238b6ebed01f548e23b9220a95afa686" {
		t.Fatal(d, err)
	}
	v.Material.Blob.DEK = []byte{2}
	v.Material.Blob.Chunks = []nextwire.ObjectID{{3}, {3}}
	newD, err := nextwire.SuppliedSnapshotDigest(cs, scope, key, snapshotBudget)
	if err != nil || newD != d {
		t.Fatal(newD, err)
	}
	v.Metadata.Name = "different"
	changed, err := nextwire.SuppliedSnapshotDigest(cs, scope, key, snapshotBudget)
	if err != nil || changed == d {
		t.Fatal(changed, err)
	}
	v.Metadata.Name = "x"
	changed, err = nextwire.SuppliedSnapshotDigest(cs, nextwire.ScopeID{2}, key, snapshotBudget)
	if err != nil || changed == d {
		t.Fatal(changed, err)
	}
	v.Material.Blob.SHA384[0] ^= 1
	changed, err = nextwire.SuppliedSnapshotDigest(cs, scope, key, snapshotBudget)
	if err != nil || changed == d {
		t.Fatal(changed, err)
	}
}
