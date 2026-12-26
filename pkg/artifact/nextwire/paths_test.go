package nextwire

import (
	"bytes"
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
)

func pathID(i byte) *ObjectID { v := ObjectID{i}; return &v }

var pathBudget = PayloadBudget{MaxBytes: 4096, MaxItems: 128}

func TestPositionalPathIndependentVectors(t *testing.T) {
	t.Parallel()
	for _, depth := range []uint64{1, 2, 3, 4, 5} {
		sub := uint64(0)
		if depth > 3 {
			sub = depth - 3
		}
		upper := [][]*ObjectID{}
		var upperRaw [][]byte
		for row := uint64(1); row < sub; row++ {
			upper = append(upper, []*ObjectID{pathID(byte(1 + row))})
			upperRaw = append(upperRaw, directArray(directBstr(upper[len(upper)-1][0][:])))
		}
		index := &PathIndexPayload{Upper: upper, Pages: []ObjectID{{20}}}
		want := directArray(directArray(upperRaw...), directArray(directBstr(index.Pages[0][:])))
		raw, err := EncodePathIndex(index, depth, pathBudget)
		if err != nil || !bytes.Equal(raw, want) {
			t.Fatal(depth, err)
		}
		decoded, err := DecodePathIndex(want, depth, pathBudget)
		if err != nil {
			t.Fatal(depth, err)
		}
		page := PathPagePayload{}
		var pageRaw [][]byte
		for row := sub; row < depth; row++ {
			id := pathID(byte(row + 1))
			page = append(page, []*ObjectID{id})
			pageRaw = append(pageRaw, directArray(directBstr(id[:])))
		}
		wantPage := directArray(pageRaw...)
		raw, err = EncodePathPage(page, depth, pathBudget)
		if err != nil || !bytes.Equal(raw, wantPage) {
			t.Fatal(depth, err)
		}
		decodedPage, err := DecodePathPage(wantPage, depth, pathBudget)
		if err != nil {
			t.Fatal(depth, err)
		}
		hints, err := SelectedPath(decoded, decodedPage, ObjectID{1}, depth, 0, pathBudget)
		if err != nil || len(hints) != int(depth-1) {
			t.Fatal(depth, err)
		}
		for i, id := range hints {
			if id != (ObjectID{byte(i + 2)}) {
				t.Fatal(depth, i, id)
			}
		}
	}
}
func TestPositionalPathRejectOldSparseAndBrokenSelection(t *testing.T) {
	t.Parallel()
	root := ObjectID{1}
	// Normative depth2 page is root + interior level; direct manual
	// old sparse index used [ordinal,ref] instead of direct ref.
	id := ObjectID{3}
	old := directArray(directArray(), directArray(directArray([]byte{0}, directBstr(id[:]))))
	if v, err := DecodePathIndex(old, 2, pathBudget); v != nil || err == nil {
		t.Fatal("sparse tuple accepted", err)
	}
	index := &PathIndexPayload{Upper: [][]*ObjectID{}, Pages: []ObjectID{id}}
	page := PathPagePayload{{&root}, {pathID(4), nil}}
	if got, err := SelectedPath(index, page, root, 2, 0, pathBudget); err != nil || len(got) != 1 || got[0] != (ObjectID{4}) {
		t.Fatal(got, err)
	}
	for _, leaf := range []uint64{4, 8, 16} {
		if got, err := SelectedPath(index, page, root, 2, leaf, pathBudget); got != nil || err == nil {
			t.Fatal(leaf, got, err)
		}
	}
	if got, err := SelectedPath(index, page, ObjectID{9}, 2, 0, pathBudget); got != nil || err == nil {
		t.Fatal("root mismatch", err)
	}
	if got, err := SelectedPath(&PathIndexPayload{Upper: [][]*ObjectID{}, Pages: []ObjectID{}}, page, root, 2, 0, pathBudget); got != nil || err == nil {
		t.Fatal("missing page", err)
	}
	if _, err := EncodePathPage(page, 2, PayloadBudget{MaxBytes: 4096, MaxItems: 2}); !errors.Is(err, ErrPayloadBudget) {
		t.Fatal(err)
	}
	if _, err := EncodePathIndex(index, 33, pathBudget); !errors.Is(err, artifact.ErrInvalid) {
		t.Fatal(err)
	}
	// Decoder structural budget and noncanonical array shape.
	if v, err := DecodePathIndex([]byte{0x82, 0x80, 0x9a, 0x7f, 0xff, 0xff, 0xff}, 2, pathBudget); v != nil || !errors.Is(err, ErrPayloadBudget) {
		t.Fatal(v, err)
	}
}
