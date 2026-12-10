// Package artifact implements version 2 Artifact changes and their register.
package artifact

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"unicode/utf8"

	"github.com/fxamacker/cbor/v2"
)

const (
	Opaque = "opaque"
	Text   = "text"
	Dotenv = "dotenv"

	MaxInlineBytes = 32 << 10
	maxFrameBytes  = 1 << 20
)

type ID [16]byte
type Digest [48]byte

type Version struct {
	_        struct{} `cbor:",toarray"`
	Commit   Digest
	Artifact ID
}

type Metadata struct {
	_           struct{} `cbor:",toarray"`
	Name        string
	MediaType   string
	Mode        string
	Tags        []string
	Annotations map[string]string
}

type BlobReference struct {
	_        struct{} `cbor:",toarray"`
	Size     uint64
	SHA384   Digest
	Manifest Digest
}

type Material struct {
	Inline *[]byte        `cbor:"0,keyasint,omitempty"`
	Blob   *BlobReference `cbor:"1,keyasint,omitempty"`
}

type Artifact struct {
	_        struct{} `cbor:",toarray"`
	Metadata Metadata
	Material Material
}

type Change struct {
	_        struct{} `cbor:",toarray"`
	Artifact ID
	Observed []Version
	Value    *Artifact // nil writes a tombstone
}

type Changes struct {
	_     struct{} `cbor:",toarray"`
	Kind  string
	Nonce ID
	Edits []Change
}

var ErrInvalid = errors.New("invalid artifact change")

// Encode returns the deterministic CBOR plaintext of a changes payload.
func (c *Changes) Encode() ([]byte, error) {
	if err := c.validate(); err != nil {
		return nil, err
	}
	enc, err := cbor.CoreDetEncOptions().EncMode()
	if err != nil {
		return nil, err
	}
	b, err := enc.Marshal(c)
	if len(b) > maxFrameBytes {
		return nil, ErrInvalid
	}
	return b, err
}

// DecodeChanges rejects alternate encodings before their values enter a register.
func DecodeChanges(b []byte) (*Changes, error) {
	if len(b) > maxFrameBytes {
		return nil, ErrInvalid
	}
	dec, err := (cbor.DecOptions{
		DupMapKey: cbor.DupMapKeyEnforcedAPF, IndefLength: cbor.IndefLengthForbidden,
		TagsMd: cbor.TagsForbidden, ExtraReturnErrors: cbor.ExtraDecErrorUnknownField,
		MaxNestedLevels: 12, MaxArrayElements: 4096, MaxMapPairs: 4096,
	}).DecMode()
	if err != nil {
		return nil, err
	}
	var changes Changes
	if err := dec.Unmarshal(b, &changes); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	canonical, err := changes.Encode()
	if err != nil || !bytes.Equal(b, canonical) {
		return nil, ErrInvalid
	}
	return &changes, nil
}

func (c *Changes) validate() error {
	if c.Kind != "changes" || len(c.Edits) == 0 || len(c.Edits) > 4096 {
		return ErrInvalid
	}
	for i := range c.Edits {
		e := &c.Edits[i]
		if i > 0 && bytes.Compare(c.Edits[i-1].Artifact[:], e.Artifact[:]) >= 0 {
			return ErrInvalid
		}
		if e.Observed == nil || len(e.Observed) > 4096 {
			return ErrInvalid
		}
		for j := range e.Observed {
			v := &e.Observed[j]
			if v.Artifact != e.Artifact || j > 0 && bytes.Compare(e.Observed[j-1].Commit[:], v.Commit[:]) >= 0 {
				return ErrInvalid
			}
		}
		if e.Value != nil && !e.Value.valid() {
			return ErrInvalid
		}
	}
	return nil
}

func (a *Artifact) valid() bool {
	m := &a.Metadata
	if m.Name == "" || !utf8.ValidString(m.Name) || !utf8.ValidString(m.MediaType) ||
		(m.Mode != Opaque && m.Mode != Text && m.Mode != Dotenv) ||
		m.Tags == nil || m.Annotations == nil || len(m.Tags) > 4096 || len(m.Annotations) > 4096 ||
		!slices.IsSorted(m.Tags) {
		return false
	}
	for i, t := range m.Tags {
		if !utf8.ValidString(t) || i > 0 && t == m.Tags[i-1] {
			return false
		}
	}
	for k, v := range m.Annotations {
		if !utf8.ValidString(k) || !utf8.ValidString(v) {
			return false
		}
	}
	if a.Material.Inline == nil {
		return a.Material.Blob != nil
	}
	return a.Material.Blob == nil && *a.Material.Inline != nil && len(*a.Material.Inline) <= MaxInlineBytes
}
