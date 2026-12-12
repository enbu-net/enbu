// Package artifact implements version 2 Artifact changes and their register.
package artifact

import (
	"bytes"
	"crypto/sha512"
	"errors"
	"maps"
	"slices"
	"unicode/utf8"
)

const (
	ChangesKind = "changes"
	Opaque      = "opaque"
	Text        = "text"
	Dotenv      = "dotenv"

	MaxInlineBytes = 32 << 10
	MaxFrameBytes  = 1 << 20
)

type ID [16]byte
type Digest [48]byte

type Version struct {
	_        struct{} `cbor:",toarray"`
	Commit   Digest
	Artifact ID
}

type Metadata struct {
	_           struct{}          `cbor:",toarray"`
	Name        string            `json:"name"`
	MediaType   string            `json:"mediaType"`
	Mode        string            `json:"mode"`
	Tags        []string          `json:"tags"`
	Annotations map[string]string `json:"annotations"`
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

// MaterialIdentity identifies verified plaintext independently of its storage.
type MaterialIdentity struct {
	Size   uint64
	Digest Digest
}

// Identity returns the identity declared by this material. Readers verify an
// external value against this identity when they load and decrypt its bytes.
func (m Material) Identity() MaterialIdentity {
	if m.Blob != nil {
		return MaterialIdentity{Size: m.Blob.Size, Digest: m.Blob.SHA384}
	}
	if m.Inline != nil {
		return MaterialIdentity{Size: uint64(len(*m.Inline)), Digest: sha512.Sum384(*m.Inline)}
	}
	return MaterialIdentity{}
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
	_       struct{} `cbor:",toarray"`
	Kind    string
	Nonce   ID
	Edits   []Change
	Origins []Digest
}

var ErrAuthority = errors.New("artifact operation lacks verified authority")

var ErrConflict = errors.New("artifact candidates need explicit resolution")

var ErrControlFork = errors.New("workspace has concurrent Control heads")

var ErrInvalid = errors.New("invalid artifact change")

// Encode returns the deterministic CBOR plaintext of a changes payload.
func (c *Changes) Encode() ([]byte, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	return EncodeFrame(c)
}

// DecodeChanges validates syntax, canonical encoding and change semantics.
func DecodeChanges(b []byte) (*Changes, error) {
	var changes Changes
	if err := DecodeFrame(b, &changes); err != nil {
		return nil, err
	}
	if err := changes.Validate(); err != nil {
		return nil, err
	}
	return &changes, nil
}

// A recovery can itself fall outside another cut. Keep all earlier
// attempts in a canonical set so any one of them can be acknowledged.
func validOrigins(ids []Digest) bool {
	if len(ids) == 0 {
		return ids == nil
	}
	return len(ids) <= 4096 && ids[0] != (Digest{}) && UniqueDigests(ids)
}

func (c *Changes) Validate() error {
	if !validOrigins(c.Origins) {
		return ErrInvalid
	}
	if c.Kind != ChangesKind || len(c.Edits) == 0 || len(c.Edits) > 4096 {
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
		if e.Value != nil && !e.Value.Valid() {
			return ErrInvalid
		}
	}
	return nil
}

func (a *Artifact) Valid() bool {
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

func UniqueDigests(ids []Digest) bool {
	return ids != nil && slices.IsSortedFunc(ids, CompareDigest) && len(slices.Compact(slices.Clone(ids))) == len(ids)
}

func CompareDigest(a, b Digest) int { return bytes.Compare(a[:], b[:]) }

func CompareVersions(a, b Version) int {
	if order := CompareDigest(a.Commit, b.Commit); order != 0 {
		return order
	}
	return slices.Compare(a.Artifact[:], b.Artifact[:])
}

func Equivalent(a, b *Artifact) bool {
	if a == nil || b == nil {
		return a == b
	}
	return sameMaterial(a.Material, b.Material) && a.Metadata.Equal(&b.Metadata)
}

func (m *Metadata) Equal(other *Metadata) bool {
	return m.Name == other.Name && m.MediaType == other.MediaType && m.Mode == other.Mode && slices.Equal(m.Tags, other.Tags) && maps.Equal(m.Annotations, other.Annotations)
}
