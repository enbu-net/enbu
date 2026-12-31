package next

import (
	"testing"

	wire "github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// The independent oracle is the set difference between created and
// explicitly observed versions. Check every delivery order, including a
// delete that arrives before its parent and a late concurrent edit.
func TestRegisterAllDeliveryOrders(t *testing.T) {
	t.Parallel()
	var count int
	var enumerate func([]int, int)
	enumerate = func(seq []int, pos int) {
		if pos == len(seq) {
			count++
			checkDelivery(t, seq)
			return
		}
		for i := pos; i < len(seq); i++ {
			seq[i], seq[pos] = seq[pos], seq[i]
			enumerate(seq, pos+1)
			seq[i], seq[pos] = seq[pos], seq[i]
		}
	}
	enumerate([]int{1, 2, 3, 4, 5}, 0)
	if count != 120 {
		t.Fatal(count)
	}
}

func checkDelivery(t *testing.T, seq []int) {
	t.Helper()
	const name = "payload"
	v := emptyView(Scope{7})
	id := fileID(v.scope, name)
	writer := DeviceID{1}
	v.members[writer] = &member{Role: Writer}
	refs := [][]byte{nil, {}, {1}, {1}, {2}, {3}}
	edits := make([]*change, 0, len(seq))
	expected := map[byte]bool{1: true, 2: true, 3: true, 4: true, 5: true}
	for _, entry := range seq {
		e := wire.Edit{Artifact: id}
		if entry != 4 {
			e.Value = material(name)
		}
		for _, parent := range refs[entry] {
			delete(expected, parent)
			e.Observed = append(e.Observed, wire.VersionID{Artifact: id, Commit: wire.StatementID{parent}})
		}
		edits = append(edits, &change{author: writer, id: wire.StatementID{byte(entry)}, edits: []wire.Edit{e}})
	}
	v.replay(edits)
	if v.invalid+v.pending != 0 || len(v.live) != len(expected) {
		t.Fatal(seq)
	}
	for k, x := range v.live {
		if !expected[k.Commit[0]] || (x.Value == nil) != (k.Commit[0] == 4) {
			t.Fatal(seq)
		}
	}
}
