package next

import (
	"bytes"
	"testing"
)

func TestTerabyteAddressing(t *testing.T) {
	t.Parallel()
	s := Scope{7}
	for _, n := range []uint64{0, 1, 1<<32 + 13, 1 << 40, 1<<40 + 1, 1 << 50, ^uint64(0)} {
		x := &stream{ID: ID{7}, Key: make([]byte, 32), Size: n}
		v, err := x.value("arbitrary.bin")
		if err != nil {
			t.Fatal(err)
		}
		got, err := descriptor(v)
		if err != nil || got.Size != n || len(v.Material.Inline) > 160 {
			t.Fatalf("bad descriptor %d", n)
		}
		if n == 0 {
			continue
		}
		plan := chunks(s, v)
		count := partCount(n)
		if len(plan) != 1 || count != (n-1)/ChunkSize+1 {
			t.Fatal(n)
		}
		name, last, err := target(s, plan[0], count-1)
		if err != nil || !last || name != part(prefix(s, x.ID), count-1) {
			t.Fatal(n, err)
		}
		raw, err := x.piece(count-1, []byte{0, 255}, true)
		if err != nil {
			t.Fatal(err)
		}
		data, err := got.piece(count-1, raw, false)
		if err != nil || !bytes.Equal(data, []byte{0, 255}) {
			t.Fatal("chunk ordinal", count)
		}
		if _, err := got.piece(count, raw, false); err == nil {
			t.Fatal("wrong chunk ordinal")
		}
		if n == 1<<40 {
			t.Logf("1 TiB -> %d chunks, descriptor %d bytes, retirement entries %d", count, len(v.Material.Inline), len(plan))
		}
	}
}
