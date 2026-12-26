package nextwire_test

import (
	"bytes"
	"encoding/hex"
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func TestRosterIndexIndependentVector(t *testing.T) {
	t.Parallel()
	var e nextwire.RosterRef
	copy(e.First[:], bytes.Repeat([]byte{1}, 16))
	copy(e.Page[:], bytes.Repeat([]byte{2}, 32))
	e.Key = []byte{3, 4}
	wire, err := nextwire.EncodeRosterIndex([]nextwire.RosterRef{e}, rosterLimit)
	if err != nil {
		t.Fatal(err)
	}
	want := "818350" + hex.EncodeToString(e.First[:]) + "5820" + hex.EncodeToString(e.Page[:]) + "420304"
	if hex.EncodeToString(wire) != want {
		t.Fatalf("wire=%x want=%s", wire, want)
	}
	decoded, err := nextwire.DecodeRosterIndex(wire, len(wire))
	if err != nil || len(decoded) != 1 || decoded[0].First != e.First || decoded[0].Page != e.Page || !bytes.Equal(decoded[0].Key, e.Key) {
		t.Fatal(decoded, err)
	}
	if _, err := nextwire.DecodeRosterIndex(wire, len(wire)-1); !errors.Is(err, artifact.ErrInvalid) {
		t.Fatal(err)
	}
}

func TestRosterIndexBoundariesAndMalformed(t *testing.T) {
	t.Parallel()
	empty, err := nextwire.EncodeRosterIndex([]nextwire.RosterRef{}, 1)
	if err != nil || !bytes.Equal(empty, []byte{0x80}) {
		t.Fatal(empty, err)
	}
	if _, err := nextwire.DecodeRosterIndex([]byte{0xf6}, 1); !errors.Is(err, artifact.ErrInvalid) {
		t.Fatal(err)
	}
	if _, err := nextwire.DecodeRosterIndex([]byte{0x98, 0}, 2); !errors.Is(err, artifact.ErrInvalid) {
		t.Fatal(err)
	}
	for _, entries := range [][]nextwire.RosterRef{
		{{First: nextwire.PersonID{1}, Page: nextwire.ObjectID{1}, Key: []byte{1}}, {First: nextwire.PersonID{1}, Page: nextwire.ObjectID{2}, Key: []byte{1}}},
		{{First: nextwire.PersonID{2}, Page: nextwire.ObjectID{1}, Key: []byte{1}}, {First: nextwire.PersonID{1}, Page: nextwire.ObjectID{2}, Key: []byte{1}}},
		{{First: nextwire.PersonID{1}, Page: nextwire.ObjectID{1}, Key: []byte{1}}, {First: nextwire.PersonID{2}, Page: nextwire.ObjectID{1}, Key: []byte{1}}},
		{{First: nextwire.PersonID{1}, Page: nextwire.ObjectID{1}, Key: []byte{}}},
	} {
		if _, err := nextwire.EncodeRosterIndex(entries, rosterLimit); !errors.Is(err, artifact.ErrInvalid) {
			t.Fatal(err)
		}
		wire, err := artifact.EncodeBounded(entries, rosterLimit)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := nextwire.DecodeRosterIndex(wire, rosterLimit); !errors.Is(err, artifact.ErrInvalid) {
			t.Fatal(err)
		}
	}
	entries := make([]nextwire.RosterRef, nextwire.MaxRosterIndexRefs+1)
	for i := range entries {
		entries[i].First[0] = byte(i >> 8)
		entries[i].First[1] = byte(i)
		entries[i].Page[0] = byte(i >> 8)
		entries[i].Page[1] = byte(i)
		entries[i].Key = []byte{1}
	}
	wire, err := nextwire.EncodeRosterIndex(entries[:len(entries)-1], rosterLimit)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := nextwire.DecodeRosterIndex(wire, rosterLimit); err != nil {
		t.Fatal(err)
	}
	if _, err := nextwire.EncodeRosterIndex(entries, rosterLimit); !errors.Is(err, artifact.ErrInvalid) {
		t.Fatal(err)
	}
}

func TestIndexedRosterCommitmentFences(t *testing.T) {
	t.Parallel()
	p, q := rosterPerson(1, 1), rosterPerson(2, 1)
	pages := [][]byte{encodeRoster(t, []nextwire.RosterPerson{p}), encodeRoster(t, []nextwire.RosterPerson{q})}
	entries := []nextwire.RosterRef{{First: p.ID, Page: nextwire.ObjectID{1}, Key: []byte{1}}, {First: q.ID, Page: nextwire.ObjectID{2}, Key: []byte{2}}}
	want, err := nextwire.RosterCommitment(pages, rosterLimit, rosterLimit)
	if err != nil {
		t.Fatal(err)
	}
	d, err := nextwire.IndexedRosterCommitment(entries, pages, rosterLimit, rosterLimit)
	if err != nil || want != d {
		t.Fatal(d, err)
	}
	if _, err := nextwire.IndexedRosterCommitment(entries, pages[:1], rosterLimit, rosterLimit); !errors.Is(err, artifact.ErrInvalid) {
		t.Fatal(err)
	}
	if _, err := nextwire.IndexedRosterCommitment(entries, [][]byte{pages[1], pages[0]}, rosterLimit, rosterLimit); !errors.Is(err, artifact.ErrInvalid) {
		t.Fatal(err)
	}
	entries[1].First[15]++
	if _, err := nextwire.IndexedRosterCommitment(entries, pages, rosterLimit, rosterLimit); !errors.Is(err, artifact.ErrInvalid) {
		t.Fatal(err)
	}
}

func TestRosterInventoryDensePathPageCardinality(t *testing.T) {
	t.Parallel()
	first, second := rosterPerson(1, 1), rosterPerson(2, 1)
	leaf0, leaf64, leaf128 := uint64(0), uint64(64), uint64(128)
	first.Leaf = &leaf0
	for _, c := range []struct {
		leaf  *uint64
		n     uint64
		dense bool
	}{{&leaf64, 2, true}, {&leaf128, 3, false}} {
		second.Leaf = c.leaf
		page := encodeRoster(t, []nextwire.RosterPerson{first, second})
		refs := []nextwire.RosterRef{{First: first.ID, Page: nextwire.ObjectID{1}, Key: []byte{1}}}
		inv, err := nextwire.IndexedRosterCommitmentInventory(refs, [][]byte{page}, rosterLimit, rosterLimit)
		if err != nil {
			t.Fatal(err)
		}
		if n, ok := inv.DensePathPageCount(); n != c.n || ok != c.dense {
			t.Fatal(n, ok, c)
		}
	}
}
