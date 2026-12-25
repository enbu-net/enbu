package nexttrust

import (
	"bytes"
	"crypto/sha512"
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func TestMembershipRekeyStateRejectsAnotherOldMaterialKey(t *testing.T) {
	t.Parallel()
	var id nextwire.VersionID
	id.Commit[0] = 1
	id.Artifact[0] = 1
	var a, b, c nextwire.ObjectID
	a[0] = 1
	b[0] = 2
	c[0] = 3
	old := &nextwire.BlobMaterial{Size: 16, DEK: bytes.Repeat([]byte{1}, 32), Chunks: []nextwire.ObjectID{a}}
	other := bytes.Repeat([]byte{2}, 32)
	state := &candidateMembershipRekeyState{total: 2, remaining: []candidatePendingRekey{{version: id, chunks: []nextwire.ObjectID{a}}}, usedKeys: map[[48]byte]bool{sha512.Sum384(old.DEK): true, sha512.Sum384(other): true}, usedChunks: map[nextwire.ObjectID]bool{a: true, b: true}}
	reused := &nextwire.BlobMaterial{Size: 16, DEK: other, Chunks: []nextwire.ObjectID{c}}
	if err := state.replace(id, old, reused); !errors.Is(err, ErrCandidateMembershipTransition) {
		t.Fatal(err)
	}
	reused.DEK = bytes.Repeat([]byte{3}, 32)
	reused.Chunks = []nextwire.ObjectID{b}
	if err := state.replace(id, old, reused); !errors.Is(err, ErrCandidateMembershipTransition) {
		t.Fatal(err)
	}
	reused.Chunks = []nextwire.ObjectID{c}
	if err := state.replace(id, old, reused); err != nil || state.pending() {
		t.Fatal(err, state.pending())
	}
}
