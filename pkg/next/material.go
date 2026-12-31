package next

import (
	"bytes"
	"context"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	"github.com/enbu-net/enbu/pkg/artifact"
	wire "github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// File length and chunk count never enter an allocation. The fixed
// descriptor lives inside the authenticated, encrypted value. A chunk's
// stable address is its private stream identifier and its exact ordinal.
const (
	inlineLimit = 64 << 10
	ChunkSize   = 4 << 20
	streamMedia = "application/vnd.enbu.stream.v1"
)

type stream struct {
	_          struct{} `cbor:",toarray"`
	Salt       [16]byte
	ID         ID
	Key        []byte
	Size       uint64
	Generation uint64
	Sum        ID
}

func partCount(size uint64) uint64 {
	if size == 0 {
		return 0
	}
	return 1 + (size-1)/ChunkSize
}

// The namespace is independent of the audience. A stream key stays in the
// private journal until its signed descriptor is published, so parts sent
// under an earlier roster disclose nothing to that roster. The signed
// generation, not the address, tells which removals a stream postdates.
func streamID(scope Scope, author DeviceID, name string, salt [16]byte) ID {
	h := sha256.New()
	h.Write(associated(scope, "stream"))
	h.Write(author[:])
	h.Write(salt[:])
	h.Write([]byte(name))
	return ID(h.Sum(nil))
}

func (c *Client) fresh(v *view, name string) *stream {
	x := &stream{Key: make([]byte, 32), Generation: v.snap.Rotation.Generation}
	rand.Read(x.Key)
	rand.Read(x.Salt[:])
	x.ID = streamID(v.scope, c.id, name, x.Salt)
	return x
}

func prefix(s Scope, id ID) string            { return chunkPrefix + scopeName(s) + "-" + hexID(id) }
func part(base string, ordinal uint64) string { return fmt.Sprintf("%s-%016x", base, ordinal) }

func (x *stream) piece(index uint64, p []byte, encrypt bool) ([]byte, error) {
	aad := binary.BigEndian.AppendUint64(x.ID[:], index)
	// Separate subkeys keep long streams below the per-key GCM usage
	// bound. The standard library supplies both HKDF and random nonces.
	key, err := hkdf.Key(sha256.New, x.Key, x.ID[:], string(aad), 32)
	if err != nil {
		return nil, err
	}
	defer clear(key)
	return crypt(key, p, aad, encrypt)
}

func (x *stream) value(name string) (*wire.ArtifactValue, error) {
	raw, err := artifact.EncodeBounded(x, 512)
	if err != nil {
		return nil, err
	}
	m := material(name)
	m.Metadata.MediaType = streamMedia
	m.Material.Inline = raw
	return m, nil
}

var errInline = errors.New("inline value")

func descriptor(v *wire.ArtifactValue) (*stream, error) {
	if v == nil {
		return nil, errInline
	}
	if v.Material.Blob != nil || len(v.Material.Inline) > inlineLimit {
		return nil, ErrInvalid
	}
	if v.Metadata.MediaType == "" {
		return nil, errInline
	}
	if v.Metadata.MediaType != streamMedia {
		return nil, ErrInvalid
	}
	var x stream
	if artifact.DecodeBounded(v.Material.Inline, &x, 512) != nil || len(x.Key) != 32 || x.ID == (ID{}) {
		return nil, ErrInvalid
	}
	return &x, nil
}

func checkStream(s Scope, id DeviceID, generation uint64, value *wire.ArtifactValue) error {
	d, err := descriptor(value)
	if errors.Is(err, errInline) {
		return nil
	}
	if err != nil {
		return err
	}
	defer clear(d.Key)
	if d.Generation != generation || d.ID != streamID(s, id, value.Metadata.Name, d.Salt) {
		return ErrInvalid
	}
	return nil
}

func material(name string) *wire.ArtifactValue {
	return &wire.ArtifactValue{Metadata: wire.Metadata{Name: name, Merge: wire.MergeOpaque, Tags: []string{}, Annotations: map[string]string{}}}
}

func wipe(x *wire.ArtifactValue) {
	if x != nil {
		clear(x.Material.Inline)
	}
}

type extent struct {
	_     struct{} `cbor:",toarray"`
	Base  string
	Count uint64
}

// In-memory multi-edit callers can also stage ciphertext locally. The
// streaming upload path needs no second file-sized copy on the device.
func (c *Client) stageValue(ctx context.Context, v *view, name string, data []byte, q *queued) (*wire.ArtifactValue, error) {
	if len(data) <= inlineLimit {
		value := material(name)
		value.Material.Inline = append([]byte{}, data...)
		return value, nil
	}
	x := c.fresh(v, name)
	defer clear(x.Key)
	x.Size = uint64(len(data))
	x.Sum = hash(data)
	span := &extent{Base: prefix(v.scope, x.ID)}
	q.Parts = append(q.Parts, span)
	for len(data) > 0 {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		n := min(len(data), ChunkSize)
		raw, err := x.piece(span.Count, data[:n], true)
		if err != nil {
			return nil, err
		}
		// A failed atomic write can leave its destination in place.
		key := part(span.Base, span.Count)
		span.Count++
		if err := c.local.Write(key, raw); err != nil {
			return nil, err
		}
		data = data[n:]
	}
	return x.value(name)
}

type chunkReader func(string) ([]byte, error)

func (c *Client) reader(ctx context.Context) chunkReader {
	return func(k string) ([]byte, error) { return c.remote.Get(ctx, k) }
}

func (x *stream) read(s Scope, get chunkReader, write func(uint64, []byte) error) error {
	base := prefix(s, x.ID)
	sum := sha256.New()
	remaining := x.Size
	for i := range partCount(x.Size) {
		raw, err := get(part(base, i))
		if err != nil {
			return err
		}
		if len(raw) > ChunkSize+64 {
			return ErrInvalid
		}
		p, err := x.piece(i, raw, false)
		if err != nil || uint64(len(p)) != min(remaining, ChunkSize) {
			clear(p)
			return ErrInvalid
		}
		sum.Write(p)
		remaining -= uint64(len(p))
		err = write(i, p)
		clear(p)
		if err != nil {
			return err
		}
	}
	if remaining != 0 || !bytes.Equal(sum.Sum(nil), x.Sum[:]) {
		return ErrInvalid
	}
	return nil
}

func copyValue(s Scope, v *wire.ArtifactValue, get chunkReader, dst io.Writer) error {
	if v == nil {
		return ErrMissing
	}
	x, err := descriptor(v)
	if err != nil && !errors.Is(err, errInline) {
		return err
	}
	write := func(_ uint64, p []byte) error {
		n, err := dst.Write(p)
		if err == nil && n != len(p) {
			return io.ErrShortWrite
		}
		return err
	}
	if x == nil {
		return write(0, v.Material.Inline)
	}
	defer clear(x.Key)
	return x.read(s, get, write)
}

func readAll(s Scope, v *wire.ArtifactValue, get chunkReader) ([]byte, error) {
	var buf bytes.Buffer
	err := copyValue(s, v, get, &buf)
	if err != nil {
		clear(buf.Bytes())
		return nil, err
	}
	return buf.Bytes(), nil
}

func chunks(s Scope, v *wire.ArtifactValue) []string {
	d, _ := descriptor(v)
	if d == nil {
		return nil
	}
	defer clear(d.Key)
	if d.Size == 0 {
		return nil
	}
	return []string{part(prefix(s, d.ID), partCount(d.Size))}
}
