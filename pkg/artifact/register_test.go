package artifact

import (
	"bytes"
	"encoding/hex"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func edit(id byte, value *Artifact, parents ...byte) Change {
	artifact := ID{id}
	observed := make([]Version, 0, len(parents))
	for _, parent := range parents {
		observed = append(observed, Version{Commit: Digest{parent}, Artifact: artifact})
	}
	return Change{Artifact: artifact, Observed: observed, Value: value}
}

func changes(edits ...Change) *Changes { return &Changes{Kind: "changes", Edits: edits} }

func inline(data []byte) *Artifact {
	return &Artifact{
		Metadata: Metadata{Name: ".env", MediaType: "text/plain", Mode: Dotenv,
			Tags: []string{}, Annotations: map[string]string{}},
		Material: Material{Inline: &data},
	}
}

func TestChangesWireVector(t *testing.T) {
	t.Parallel()
	// ["changes", h'00...00', [[h'01...00', [], null]], null]
	golden := "84676368616e67657350" + strings.Repeat("00", 16) + "81835001" + strings.Repeat("00", 15) + "80f6f6"
	b, err := hex.DecodeString(golden)
	if err != nil {
		t.Fatal(err)
	}
	sample := changes(edit(1, nil))
	got, err := sample.Encode()
	if err != nil || !bytes.Equal(got, b) {
		t.Fatalf("encoding = %x, %v", got, err)
	}
	decoded, err := DecodeChanges(b)
	if err != nil || !reflect.DeepEqual(sample, decoded) {
		t.Fatalf("decoded = %+v, %v", decoded, err)
	}
	for _, invalid := range [][]byte{append(slices.Clone(b), 0), append([]byte{0x98, 4}, b[1:]...), b[:len(b)-1]} {
		if _, err := DecodeChanges(invalid); !errors.Is(err, ErrInvalid) {
			t.Fatalf("accepted invalid encoding %x", invalid)
		}
	}
}

func TestMaterialRoundTrip(t *testing.T) {
	t.Parallel()
	for _, value := range []*Artifact{inline([]byte{}), inline([]byte("# keep\r\nA='one'\r\n")), inline([]byte{0, 255, 0})} {
		sample := changes(edit(1, value))
		encoded, err := sample.Encode()
		if err != nil {
			t.Fatal(err)
		}
		got, err := DecodeChanges(encoded)
		if err != nil || !reflect.DeepEqual(sample, got) {
			t.Fatalf("round trip = %+v, %v", got, err)
		}
	}
	value := inline(nil)
	value.Material = Material{Blob: &BlobReference{Size: 1 << 40, SHA384: Digest{1}, Manifest: Digest{2}}}
	b, err := changes(edit(1, value)).Encode()
	if err != nil {
		t.Fatal(err)
	}
	got, err := DecodeChanges(b)
	if err != nil || !reflect.DeepEqual(got.Edits[0].Value, value) {
		t.Fatalf("blob reference = %+v, %v", got, err)
	}
}

func TestRegisterDeliveryOrders(t *testing.T) {
	t.Parallel()
	content := inline([]byte("v"))
	log := []*Changes{
		changes(edit(0, content), edit(1, content)),
		changes(edit(0, content, 0), edit(1, content, 0)),
		changes(edit(0, nil, 0)),
		changes(edit(0, content, 1, 2)),
		changes(edit(0, content, 0)),
	}
	// Try every delivery order. Defer a missing dependency and then replay all
	// Commits twice, including the old tombstone and the resolved edit.
	var visit func([]int, []int)
	visit = func(order, left []int) {
		for i, n := range left {
			visit(append(slices.Clone(order), n), slices.Delete(slices.Clone(left), i, i+1))
		}
		if len(left) > 0 {
			return
		}
		var r Register
		for _, n := range order {
			if err := r.ApplyVerified(Digest{byte(n)}, log[n]); err != nil && !errors.Is(err, ErrDependency) {
				t.Fatal(err)
			}
		}
		for range 2 {
			for n, c := range log {
				if err := r.ApplyVerified(Digest{byte(n)}, c); err != nil {
					t.Fatal(err)
				}
			}
		}
		if !slices.Equal(r.Heads(ID{0}), edit(0, nil, 3, 4).Observed) ||
			!slices.Equal(r.Heads(ID{1}), edit(1, nil, 1).Observed) {
			t.Fatalf("order %v: heads %v / %v", order, r.Heads(ID{0}), r.Heads(ID{1}))
		}
	}
	visit(nil, []int{0, 1, 2, 3, 4})
}

func TestMissingDependencyKeepsWholeCommitPending(t *testing.T) {
	t.Parallel()
	var r Register
	err := r.ApplyVerified(Digest{2}, changes(edit(0, nil), edit(1, nil, 1)))
	if !errors.Is(err, ErrDependency) || len(r.Heads(ID{0})) != 0 {
		t.Fatalf("partly applied commit: %v", err)
	}
	if err := r.ApplyVerified(Digest{1}, changes(edit(0, nil))); err != nil {
		t.Fatal(err)
	}
	if err := r.ApplyVerified(Digest{2}, changes(edit(1, nil, 1))); !errors.Is(err, ErrDependency) {
		t.Fatalf("accepted another artifact as parent: %v", err)
	}
}

func FuzzDecodeChanges(f *testing.F) {
	b, err := changes(edit(1, inline([]byte{}))).Encode()
	if err != nil {
		f.Fatal(err)
	}
	f.Add(b)
	f.Fuzz(func(t *testing.T, data []byte) {
		c, err := DecodeChanges(data)
		if err != nil {
			return
		}
		out, err := c.Encode()
		if err != nil || !bytes.Equal(out, data) {
			t.Fatalf("canonical round trip: %v", err)
		}
	})
}

func TestReceiptsWithoutDropsDependentCommits(t *testing.T) {
	t.Parallel()
	receipt := func(commit, id byte, parents ...byte) Receipt {
		r := Receipt{Version: Version{Commit: Digest{commit}, Artifact: ID{id}}, Observed: []Version{}}
		for _, p := range parents {
			r.Observed = append(r.Observed, Version{Commit: Digest{p}, Artifact: ID{id}})
		}
		return r
	}
	// 3 builds on 2 in one file and also edits another; 4 builds on that.
	r, err := ReplayReceipts([]Receipt{receipt(1, 1), receipt(2, 1, 1), receipt(3, 1, 2), receipt(3, 2), receipt(4, 2, 3), receipt(5, 1, 1)})
	if err != nil {
		t.Fatal(err)
	}
	if got := len(r.ReceiptsWithout(nil)); got != 6 {
		t.Fatalf("dropped receipts without a reason: %d left", got)
	}
	left, err := ReplayReceipts(r.ReceiptsWithout(map[Digest]bool{{2}: true}))
	if err != nil {
		t.Fatal(err)
	}
	if !left.Applied(Digest{1}) || !left.Applied(Digest{5}) || left.ReceiptCount() != 2 {
		t.Fatalf("kept %v", left.Receipts())
	}
}
