package dotenv

import (
	"bytes"
	"encoding/binary"
	"testing"
	"unicode/utf16"
)

func TestRenderBytesAreIndependent(t *testing.T) {
	t.Parallel()
	source := assignmentCorpus(MaxEntries)
	doc, err := ParseDocument(source)
	if err != nil {
		t.Fatal(err)
	}
	first := doc.Bytes()
	clear(first)
	if !bytes.Equal(doc.Bytes(), source) {
		t.Fatal("caller mutation changed the document")
	}
}

func TestUTF16EncodingMatchesReference(t *testing.T) {
	t.Parallel()
	for _, order := range []binary.AppendByteOrder{binary.LittleEndian, binary.BigEndian} {
		bom := order.AppendUint16(nil, 0xfeff)
		for _, s := range []string{"", "ASCII", "色と音楽", "𠮷😀", "A\xFFB", "a\x00\r\n", string(assignmentCorpus(MaxEntries))} {
			want := bytes.Clone(bom)
			for _, unit := range utf16.Encode([]rune(s)) {
				want = order.AppendUint16(want, unit)
			}
			if got := encodeLike(bom, []byte(s)); !bytes.Equal(got, want) {
				t.Fatal("UTF-16 bytes differ from reference")
			}
		}
	}
}

func BenchmarkDocumentBytes(b *testing.B) {
	doc, err := ParseDocument(assignmentCorpus(MaxEntries))
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if len(doc.Bytes()) == 0 {
			b.Fatal("empty document")
		}
	}
}

func BenchmarkEncodeUTF16(b *testing.B) {
	text := assignmentCorpus(MaxEntries)
	bom := []byte{0xff, 0xfe}
	b.ReportAllocs()
	for b.Loop() {
		if len(encodeLike(bom, text)) == 0 {
			b.Fatal("empty document")
		}
	}
}

func BenchmarkApplyUTF16Existing(b *testing.B) {
	source := encodeLike([]byte{0xff, 0xfe}, assignmentCorpus(MaxEntries))
	doc, err := ParseDocument(source)
	if err != nil {
		b.Fatal(err)
	}
	keys, values := doc.Keys(), doc.Values()
	values[keys[len(keys)-1]] = "updated 😀"
	b.ReportAllocs()
	for b.Loop() {
		if _, err := Apply(source, keys, values); err != nil {
			b.Fatal(err)
		}
	}
}
