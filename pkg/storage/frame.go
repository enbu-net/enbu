package storage

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	"github.com/opencontainers/go-digest"
)

// A single-file backend (S3, local) stores an object as
//
//	uvarint(len(head)) head payload
//
// so a reader reaches the head, or the payload after it, with a ranged read.

// MaxFrameBytes bounds a stored object so a hostile backend cannot exhaust memory.
const MaxFrameBytes = binary.MaxVarintLen64 + MaxHeadBytes + MaxPayloadBytes

func Frame(o Object) []byte {
	if o.Kind.ArtifactObject() {
		return o.Head
	}
	var n [binary.MaxVarintLen64]byte
	out := append([]byte(nil), n[:binary.PutUvarint(n[:], uint64(len(o.Head)))]...)
	out = append(out, o.Head...)
	return append(out, o.Payload...)
}

// ReadHead reads and verifies the head of a stored object of the given size,
// and returns where the payload starts.
func ReadHead(r io.ReaderAt, size int64, rev digest.Digest) ([]byte, int64, error) {
	buf := make([]byte, min(size, binary.MaxVarintLen64))
	if _, err := r.ReadAt(buf, 0); err != nil && !errors.Is(err, io.EOF) {
		return nil, 0, err
	}
	length, n := binary.Uvarint(buf)
	// The head has its own bound, checked before anything is added, so a length
	// a hostile backend made huge cannot place the head outside the object.
	if n <= 0 || length == 0 || length > MaxHeadBytes || int64(n)+int64(length) > size || size-int64(n)-int64(length) > MaxPayloadBytes {
		return nil, 0, fmt.Errorf("%w: malformed object", ErrCorrupt)
	}
	head := make([]byte, length)
	if _, err := r.ReadAt(head, int64(n)); err != nil && !errors.Is(err, io.EOF) {
		return nil, 0, err
	}
	if Sum(head) != rev {
		return nil, 0, fmt.Errorf("%w: head does not match its revision", ErrCorrupt)
	}
	return head, int64(n) + int64(length), nil
}

// PayloadSection is a reader over the payload of a stored object.
func PayloadSection(r io.ReaderAt, size, offset int64) (*io.SectionReader, error) {
	if offset == size {
		return nil, fmt.Errorf("%w: the object has no payload", ErrNotFound)
	}
	return io.NewSectionReader(r, offset, size-offset), nil
}
