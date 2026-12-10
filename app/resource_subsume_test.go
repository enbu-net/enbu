package app

import (
	"encoding/base64"
	"testing"

	"github.com/enbu-net/enbu/pkg/environment"
	"github.com/opencontainers/go-digest"
)

// handRevisions publishes revisions of alice's default environment, each with
// the given .env text and parents, and returns their digests in order.
type handRevisions struct {
	t     *testing.T
	a     *App
	s     *session
	clock int64
}

func newRevisions(t *testing.T, a *App) *handRevisions {
	t.Helper()
	s, err := a.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return &handRevisions{t: t, a: a, s: s, clock: 1700000100}
}

func (r *handRevisions) publish(text string, parents ...digest.Digest) digest.Digest {
	r.t.Helper()
	resource := r.s.resource("default")
	cipher, err := encryptForTest(r.s, resource, map[string]string{environment.FilePrefix + ".env": base64.StdEncoding.EncodeToString([]byte(text))})
	if err != nil {
		r.t.Fatal(err)
	}
	r.clock++
	return publishRevisionAt(r.t, r.a.Storage, r.a, r.s.workspace, resource, r.s.head.Digest, cipher, r.clock, parents...)
}

func conflictKeys(read *resourceRead) []string {
	var keys []string
	for _, c := range read.conflicts {
		keys = append(keys, c.Key)
	}
	return keys
}

// A head that deleted a variable and set it again took in a concurrent head
// that only deleted it: the deletion is one it made itself and moved on from,
// so the heads merge to its value instead of conflicting.
func TestAChangeTheOtherHeadMadeAndMovedOnFromDoesNotConflict(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	if err := alice.AddVariable(bg, Env("default"), "", "K", "old"); err != nil {
		t.Fatal(err)
	}
	base := readOK(t, alice).heads[0].Digest
	r := newRevisions(t, alice)
	deleted := r.publish("OTHER=x\n", base)
	r.publish("OTHER=x\nK=new\n", deleted)
	r.publish("OTHER=x\n", base)

	read := readOK(t, alice)
	if keys := conflictKeys(read); len(read.heads) != 2 || len(keys) != 0 {
		t.Fatalf("read %d heads with conflicts on %v, want two heads and none", len(read.heads), keys)
	}
	if doc, err := read.content.Document(".env"); err != nil || doc.Values()["K"] != "new" {
		t.Fatalf("read %v %v, want K=new", doc, err)
	}
}

// The same holds when the deletion reached a third head through a merge that
// shares it with the head that set the variable again.
func TestAChangeTakenInThroughASharedMergeDoesNotConflict(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	if err := alice.AddVariable(bg, Env("default"), "", "K", "old"); err != nil {
		t.Fatal(err)
	}
	base := readOK(t, alice).heads[0].Digest
	r := newRevisions(t, alice)
	deleted := r.publish("", base)
	edited := r.publish("K=old\nA=1\n", base)
	r.publish("A=1\n", deleted, edited)
	r.publish("", base)
	r.publish("K=new\n", deleted)

	read := readOK(t, alice)
	if keys := conflictKeys(read); len(read.heads) != 3 || len(keys) != 0 {
		t.Fatalf("read %d heads with conflicts on %v, want three heads and none", len(read.heads), keys)
	}
	if doc, err := read.content.Document(".env"); err != nil || doc.Values()["K"] != "new" || doc.Values()["A"] != "1" {
		t.Fatalf("read %v %v, want K=new and A=1", doc, err)
	}
}

// A head that went back to a value older than the merge base changed the
// variable again: an ancestor of the other head holding that value before the
// base takes nothing in, so the heads still conflict.
func TestARevertToAValueBeforeTheBaseStillConflicts(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	if err := alice.AddVariable(bg, Env("default"), "", "K", "older"); err != nil {
		t.Fatal(err)
	}
	first := readOK(t, alice).heads[0].Digest
	r := newRevisions(t, alice)
	base := r.publish("K=base\n", first)
	r.publish("K=ours\n", base)
	r.publish("K=older\n", base)

	if keys := conflictKeys(readOK(t, alice)); len(keys) != 1 {
		t.Fatalf("read conflicts on %v, want one on K", keys)
	}
}
