package storage

import (
	"bytes"
	"errors"
	"io"
	"testing"
	"testing/iotest"
)

func TestReadAllReadsWholeAndBoundedPayloads(t *testing.T) {
	t.Parallel()
	data := bytes.Repeat([]byte("enbu"), 1000)
	for name, r := range map[string]func() io.Reader{
		"sized":   func() io.Reader { return BytesPayload(data) },
		"unsized": func() io.Reader { return iotest.OneByteReader(bytes.NewReader(data)) },
	} {
		got, err := ReadAll(r(), int64(len(data))+1)
		if err != nil || !bytes.Equal(got, data) {
			t.Fatalf("%s: whole read: %d bytes, %v", name, len(got), err)
		}
		if got, err := ReadAll(r(), 10); err != nil || !bytes.Equal(got, data[:10]) {
			t.Fatalf("%s: bounded read: %q, %v", name, got, err)
		}
	}
	if got, err := ReadAll(BytesPayload(nil), 10); err != nil || len(got) != 0 {
		t.Fatalf("empty payload: %q, %v", got, err)
	}
	broken := io.MultiReader(BytesPayload(data[:5]), iotest.ErrReader(io.ErrUnexpectedEOF))
	if _, err := ReadAll(broken, 100); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("a failed read was not reported: %v", err)
	}
}
