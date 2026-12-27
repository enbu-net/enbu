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
	want := "8184825820" + hex.EncodeToString(v.Version.Commit[:]) + "50" + hex.EncodeToString(v.Version.Artifact[:]) + "8285617860666f706171756580a08200405820" + hex.EncodeToString(v.Author[:]) + "f6"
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
	var digest nextwire.Digest
	copy(digest[:], bytes.Repeat([]byte{0xab}, 32))
	v.Material.Blob = &nextwire.BlobMaterial{Size: 2 * nextwire.MaterialChunkBytes, SHA256: digest, DEK: []byte{1}, Chunks: []nextwire.ObjectID{{1}, {2}}}
	c := snapshotCandidate(1, 2, v)
	cs := []nextwire.SnapshotCandidate{c}
	view, err := nextwire.SnapshotAuditView(cs, snapshotBudget)
	if err != nil {
		t.Fatal(err)
	}
	wantView := "8184825820" + hex.EncodeToString(c.Version.Commit[:]) + "50" + hex.EncodeToString(c.Version.Artifact[:]) + "8285617860666f706171756580a0821a008000005820" + hex.EncodeToString(digest[:]) + "5820" + hex.EncodeToString(c.Author[:]) + "f6"
	if hex.EncodeToString(view) != wantView {
		t.Fatalf("got %x want %s", view, wantView)
	}
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i)
	}
	scope := nextwire.ScopeID{1}
	d, err := nextwire.SuppliedSnapshotDigest(cs, scope, key, snapshotBudget)
	if err != nil || hex.EncodeToString(d[:]) != "efe6401587bbd9258169a1197a085a19df3e42980e342c6c3c7ceaa9830e5567" {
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
	v.Material.Blob.SHA256[0] ^= 1
	changed, err = nextwire.SuppliedSnapshotDigest(cs, scope, key, snapshotBudget)
	if err != nil || changed == d {
		t.Fatal(changed, err)
	}
}

// The candidate's own merge kind decides whether it keeps a merge base, also
// when the edit changed the kind. A tombstone goes by the version it replaced.
func TestSnapshotMergeBaseFollowsTheCandidate(t *testing.T) {
	t.Parallel()
	opaque, text, dotenv := nextwire.MergeOpaque, nextwire.MergeText, nextwire.MergeDotenv
	cases := map[string]struct {
		current  *nextwire.ArtifactValue
		previous nextwire.MergeKind
		ok       bool
	}{
		"opaque to text":      {snapshotValue(text, []byte("a")), opaque, true},
		"opaque to dotenv":    {snapshotValue(dotenv, []byte("a")), opaque, true},
		"text to opaque":      {snapshotValue(opaque, []byte("a")), text, false},
		"opaque to opaque":    {snapshotValue(opaque, []byte("a")), opaque, false},
		"tombstone of text":   {nil, text, true},
		"tombstone of opaque": {nil, opaque, false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c := snapshotCandidate(2, 1, tc.current)
			c.Previous = &nextwire.PreviousCandidate{Version: nextwire.VersionID{Commit: nextwire.StatementID{8}, Artifact: c.Version.Artifact}, Value: *snapshotValue(tc.previous, []byte("base"))}
			wire, err := nextwire.EncodeSnapshot([]nextwire.SnapshotCandidate{c}, snapshotBudget)
			if (err == nil) != tc.ok {
				t.Fatalf("encode error = %v, want ok = %v", err, tc.ok)
			}
			if !tc.ok {
				return
			}
			if out, err := nextwire.DecodeSnapshot(wire, snapshotBudget); err != nil || out[0].Previous == nil {
				t.Fatal("merge base lost", err)
			}
		})
	}
}
